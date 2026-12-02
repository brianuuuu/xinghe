package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func TestReadAssistantDraftStdout(t *testing.T) {
	const candidate = `{"kind":"need_clarification","questions":["需要哪个文件？"],"base_refs":[]}`
	const init = `{"event":"init","conversation_id":"conversation"}`
	const step = `{"event":"step_update","message":{"content":"draft in progress"}}`
	resultEvent := func(status, response string) string {
		return fmt.Sprintf(`{"event":"result","result":{"conversation_id":"conversation","status":%q,"response":%q,"usage":{}}}`, status, response)
	}
	longCandidate := strings.Replace(candidate, "需要哪个文件？", strings.Repeat("长", 30_000), 1)
	fenced := "```json\n" + candidate + "\n```"
	for _, tc := range []struct{ name, stdout, want string }{
		{"Antigravity NDJSON", strings.Join([]string{init, step, resultEvent("SUCCESS", candidate), ""}, "\r\n"), candidate},
		{"last successful result", strings.Join([]string{init, resultEvent("SUCCESS", "earlier"), step, resultEvent("SUCCESS", candidate), resultEvent("ERROR", "failed")}, "\n"), candidate},
		{"long NDJSON line", init + "\n" + resultEvent("SUCCESS", longCandidate), longCandidate},
		{"Antigravity JSON", fmt.Sprintf(`{"status":"SUCCESS","response":%q}`, candidate), candidate},
		{"legacy envelope", fmt.Sprintf(`{"type":"result","result":%q}`, candidate), candidate},
		{"plain candidate", candidate, candidate},
		{"raw Markdown response", init + "\n" + resultEvent("SUCCESS", fenced), fenced},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readAssistantDraft(t.Context(), RunDraftPaths{OutDir: t.TempDir()}, []byte(tc.stdout))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("candidate mismatch (got %d bytes, want %d)", len(got), len(tc.want))
			}
		})
	}
}

func TestP25DraftCLI(t *testing.T) {
	scenario := os.Getenv("XINGHE_TEST_DRAFT_CLI")
	if scenario == "" {
		return
	}
	cwd, err := os.Getwd()
	schedulerMust(t, err)
	repair := filepath.Base(cwd) == "repair"
	root := cwd
	if repair {
		root = filepath.Dir(cwd)
	}
	prompt, err := io.ReadAll(os.Stdin)
	schedulerMust(t, err)
	output := filepath.Join(cwd, "out", "draft.json")
	if !strings.Contains(string(prompt), "draft_request.json") || repair != strings.Contains(string(prompt), "sole task is to repair") ||
		!slices.Contains(os.Args, "read-only") || !slices.Contains(os.Args, output) {
		t.Fatalf("invalid read-only draft invocation: %v %s", os.Args, prompt)
	}
	log, err := os.OpenFile(filepath.Join(root, "invocations.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	schedulerMust(t, err)
	_, err = fmt.Fprintln(log, repair)
	schedulerMust(t, err)
	schedulerMust(t, log.Close())
	if scenario == "invalid_twice" || scenario == "repair" && !repair {
		schedulerMust(t, os.WriteFile(output, []byte(`{"kind":`), 0600))
		return
	}
	protocol, err := os.ReadFile(filepath.Join(root, "in", "draft_request.json"))
	schedulerMust(t, err)
	var req struct {
		BaseRefs json.RawMessage `json:"base_refs"`
	}
	schedulerMust(t, json.Unmarshal(protocol, &req))
	candidate := fmt.Sprintf(`{"kind":"need_clarification","questions":["Which input?"],"base_refs":%s}`, req.BaseRefs)
	schedulerMust(t, os.WriteFile(output, []byte(candidate), 0600))
}

type draftSubmitterFunc func(context.Context, domain.Fence, []byte, *int) error

func (f draftSubmitterFunc) SubmitAssistantDraftCandidate(ctx context.Context, fence domain.Fence, raw []byte, exitCode *int) error {
	return f(ctx, fence, raw, exitCode)
}

func seedP25DraftRun(t *testing.T, b *store.BootstrapResult, withTask bool) domain.Run {
	t.Helper()
	exe, err := os.Executable()
	schedulerMust(t, err)
	run := domain.Run{ID: "RUN-draft", MemberID: "M-001", Purpose: domain.RunPurposeDraft, State: domain.RunQueued,
		AuthorizationChangeID: "c", AuthorizationKey: "c/draft", ServiceGeneration: b.ServiceGeneration, PolicyVersion: 2,
		AppointmentRevisionID: "REV-A-001-1", FilterPolicy: domain.FilterPolicy{Mode: "none"}, CreatedAt: time.Now().UTC(),
		DraftRequest: &domain.AssistantDraftRequest{Intent: "Clarify requirements",
			BaseRefs: []domain.VersionExpectation{{Target: domain.VersionAssistantPolicy, Version: 2}}}}
	_, err = b.DB.Transact(t.Context(), domain.CommandContext{}, func(r store.TxRepository) error {
		a, err := r.Authority(domain.AuthorityQuery{MemberID: run.MemberID})
		if err != nil {
			return err
		}
		a.Member.CanBeAssistant = true
		a.Member.CLIConfig = domain.CLIConfig{Executable: exe, Args: []string{"-test.run=^TestP25DraftCLI$", "--"}}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: a.Member}); err != nil {
			return err
		}
		policy := domain.AssistantPolicy{Level: domain.AssistantL1DraftOnly, Version: run.PolicyVersion,
			MemberID: run.MemberID, AppointmentRevisionID: run.AppointmentRevisionID, UpdatedAt: run.CreatedAt}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantPolicy, AssistantPolicy: &policy}); err != nil {
			return err
		}
		if withTask {
			task, err := r.Task("T-001")
			if err != nil {
				return err
			}
			run.TaskID, run.TaskRevisionID, run.SpecRevision = task.ID, task.CurrentRevisionID, task.SpecRevision
			run.DraftRequest.BaseRefs = append(run.DraftRequest.BaseRefs, domain.VersionExpectation{DocType: domain.DocTypeTask,
				DocID: string(task.ID), RevisionID: task.CurrentRevisionID, CurrentRevision: task.CurrentRevision, SpecRevision: task.SpecRevision})
			run.ContextRefs = []domain.FixedRef{{RevisionID: task.CurrentRevisionID}}
		}
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); err != nil {
			return err
		}
		return r.AppendOutbox(domain.OutboxEvent{CauseID: "c/draft-wakeup", Topic: domain.OutboxTopicRuntimeWakeup, EventType: "run.queued",
			AggregateType: "run", AggregateID: string(run.ID), Payload: domain.OutboxPayload{RunID: run.ID}, CreatedAt: run.CreatedAt})
	})
	schedulerMust(t, err)
	return run
}

func TestP25DraftRunner(t *testing.T) {
	for _, tc := range []struct {
		name, launches string
		withTask       bool
		wantState      domain.RunState
		wantCode       domain.ErrorCode
		wantRepair     int
	}{
		{"valid", "false\n", true, domain.RunExited, "", 0},
		{"taskless", "false\n", false, domain.RunExited, "", 0},
		{"repair", "false\ntrue\n", false, domain.RunExited, "", 1},
		{"invalid_twice", "false\ntrue\n", false, domain.RunFailed, domain.ErrInvalidSubmission, 1},
		{"old_generation", "false\n", false, domain.RunFailed, domain.ErrLeaseLost, 0},
		{"policy_switch", "false\n", false, domain.RunExited, domain.ErrVersionConflict, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XINGHE_TEST_DRAFT_CLI", tc.name)
			ctx, b := testContext(t), collectorDB(t)
			run := seedP25DraftRun(t, b, tc.withTask)
			objects, err := store.NewObjectStore(b.DB.DataDir())
			schedulerMust(t, err)
			executor := NewRunExecutor(b.DB, objects, NewProcessManager(), b.DB.DataDir())
			defer executor.Close()
			path := filepath.ToSlash(filepath.Join(b.DB.DataDir(), "runtime.sqlite"))
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw"}
			sqlDB, err := sql.Open("sqlite", dsn.String())
			schedulerMust(t, err)
			defer sqlDB.Close()
			var submitErr error
			var attempts int
			executor.DraftSubmitter = draftSubmitterFunc(func(ctx context.Context, fence domain.Fence, raw []byte, exitCode *int) error {
				attempts++
				if tc.name == "old_generation" {
					_, err := sqlDB.ExecContext(ctx, "UPDATE system_meta SET value=? WHERE key='service_generation'", run.ServiceGeneration+1)
					if err != nil {
						return err
					}
				}
				if tc.name == "policy_switch" {
					_, err := b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
						now := time.Now().UTC()
						p := domain.AssistantPolicy{Level: domain.AssistantL1DraftOnly, Version: run.PolicyVersion + 1, UpdatedAt: now}
						if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantPolicy, AssistantPolicy: &p}); err != nil {
							return err
						}
						active, err := r.Run(run.ID)
						if err != nil {
							return err
						}
						active.State, active.StopRequestedAt = domain.RunStopping, &now
						return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &active, ExpectedRunState: domain.RunRunning})
					})
					if err != nil {
						return err
					}
				}
				// Exercise the runtime interface and the real storage fence. The server test
				// wires the production submitter without adding a runtime-to-docflow import.
				_, submitErr = b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
					if err := r.CheckFence(fence); err != nil {
						return err
					}
					var candidate struct {
						Kind      domain.AssistantDraftKind
						Questions []string
					}
					if err := json.Unmarshal(raw, &candidate); err != nil {
						return &domain.AppError{Code: domain.ErrInvalidSubmission, Cause: err}
					}
					if candidate.Kind != domain.AssistantDraftKindNeedClarification || !slices.Equal(candidate.Questions, []string{"Which input?"}) {
						return fmt.Errorf("unexpected fake CLI output: %s", raw)
					}
					now := time.Now().UTC()
					d := domain.AssistantDraft{ID: "DEC-draft", RunID: run.ID, TaskID: run.TaskID, MemberID: run.MemberID,
						PolicyVersion: run.PolicyVersion, Kind: candidate.Kind, Questions: candidate.Questions, BaseRefs: run.DraftRequest.BaseRefs,
						Version: 1, Status: domain.AssistantDraftStatusPendingConfirm, CreatedAt: now}
					if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantDraft, AssistantDraft: &d}); err != nil {
						return err
					}
					active, err := r.Run(run.ID)
					if err != nil {
						return err
					}
					active.State, active.EndedAt, active.ExitCode = domain.RunExited, &now, exitCode
					return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &active, ExpectedRunState: domain.RunRunning})
				})
				return submitErr
			})
			scheduler := NewWakeupScheduler(b.DB, b.DB, executor, b.ServiceGeneration)
			started, err := scheduler.StepOnce(ctx)
			schedulerMust(t, err)
			executor.workers.Wait()
			if started != 1 {
				t.Fatalf("expected one scheduled draft launch, got %d", started)
			}
			if tc.wantCode != "" {
				snapshotCode(t, submitErr, tc.wantCode)
			} else {
				schedulerMust(t, submitErr)
			}
			paths, err := InitRunDraftDir(b.DB.DataDir(), run.ID)
			schedulerMust(t, err)
			invocations, err := os.ReadFile(filepath.Join(paths.RootDir, "invocations.log"))
			schedulerMust(t, err)
			if string(invocations) != tc.launches || attempts != 1+tc.wantRepair {
				t.Fatalf("wrong number of CLI attempts: %q, %d submissions", invocations, attempts)
			}
			schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
				got, err := r.Run(run.ID)
				if err != nil {
					return err
				}
				if got.State != tc.wantState || got.EndedAt == nil || got.ExitCode == nil || *got.ExitCode != 0 {
					t.Fatalf("unexpected final run: %+v", got)
				}
				if got.State == domain.RunFailed && got.LastErrorCode != tc.wantCode {
					t.Fatalf("wrong failed run code: %+v", got)
				}
				page, err := r.List(domain.ListQuery{Kind: domain.ListDecisions, Limit: 10})
				if err != nil {
					return err
				}
				if tc.wantCode == "" {
					if len(page.Decisions) != 1 || page.Decisions[0].Status != domain.AssistantDraftStatusPendingConfirm ||
						page.Decisions[0].RunID != run.ID || page.Decisions[0].TaskID != run.TaskID {
						t.Fatalf("draft candidate was not saved for confirmation: %+v", page.Decisions)
					}
				} else if len(page.Decisions) != 0 {
					t.Fatalf("invalid or stale draft produced decisions: %+v", page.Decisions)
				}
				return nil
			}))
			for _, table := range []string{"submissions", "workdir_locks"} {
				var count int
				schedulerMust(t, sqlDB.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count))
				if count != 0 {
					t.Fatalf("draft created %d rows in %s", count, table)
				}
			}
			var repairs, firstRepairs int
			schedulerMust(t, sqlDB.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(json_extract(details_json,'$.attempt')=1),0)
				FROM runtime_audit WHERE run_id=? AND action='draft_format_repair'`, run.ID).Scan(&repairs, &firstRepairs))
			if repairs != tc.wantRepair || firstRepairs != repairs {
				t.Fatalf("unexpected repair audit count/attempt: %d/%d", repairs, firstRepairs)
			}
			if tc.name == "invalid_twice" {
				var code domain.ErrorCode
				var attempt int
				schedulerMust(t, sqlDB.QueryRowContext(ctx, `SELECT json_extract(details_json,'$.code'), json_extract(details_json,'$.attempt')
					FROM runtime_audit WHERE run_id=? AND action='draft_finished'`, run.ID).Scan(&code, &attempt))
				if code != domain.ErrInvalidSubmission || attempt != 1 {
					t.Fatalf("failed second output audit has code=%q attempt=%d", code, attempt)
				}
			}
		})
	}
}
