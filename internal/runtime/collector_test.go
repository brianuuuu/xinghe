package runtime

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func collectorDB(t *testing.T) *store.BootstrapResult {
	t.Helper()
	ctx := context.Background()
	dir, e := os.MkdirTemp("", "xinghe-collector-")
	schedulerMust(t, e)
	t.Log("retained database:", dir)
	b, e := store.Bootstrap(ctx, store.BootstrapOptions{DataDir: dir})
	schedulerMust(t, e)
	t.Cleanup(func() { schedulerMust(t, b.Close()) })
	_, e = b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		now := time.Now().UTC()
		expires := now.Add(time.Hour)
		if e := r.AppendChange(domain.Change{ID: "c", PrincipalID: "admin", Action: "assign", CreatedAt: now}); e != nil {
			return e
		}
		m := domain.Member{ID: "M-001", Name: "member", Harness: domain.HarnessCodex, Model: "fixed", Enabled: true, Version: 1}
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &m}); e != nil {
			return e
		}
		roles, e := r.List(domain.ListQuery{Kind: domain.ListRoles, Limit: 100})
		if e != nil {
			return e
		}
		appointment := domain.Appointment{ID: "a", MemberID: "M-001", RoleID: roles.Roles[0].ID, RoleRevisionID: roles.Roles[0].CurrentRevisionID, CurrentRevisionID: "REV-A-001-1", CurrentRevision: 1, IssuedBy: "admin"}
		task := domain.Task{ID: "T-001", ProjectID: "P-inbox", Kind: domain.TaskKindExecution, Title: "task", OwnerMemberID: "M-001", AppointmentRevisionID: "REV-A-001-1", BusinessState: domain.BusinessPublished, CurrentRevisionID: "REV-T-001-1", CurrentRevision: 1, SpecRevision: 1, CreatedAt: now, UpdatedAt: now}
		for _, v := range []domain.Revision{{ID: "REV-A-001-1", DocType: domain.DocTypeAppointment, DocID: "a", RevNum: 1, SpecRevision: 1}, {ID: "REV-T-001-1", DocType: domain.DocTypeTask, DocID: "T-001", RevNum: 1, SpecRevision: 1}} {
			if v.DocType == domain.DocTypeAppointment {
				v.Structured.Appointment = &appointment
			} else {
				v.Structured.Task = &domain.TaskDocument{Task: task, Goal: "fixture", AcceptanceCriteria: []string{"complete"}}
			}
			v.RawMarkdown = "fixture"
			v.ContentSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(v.RawMarkdown)))
			v.ChangeID = "c"
			v.CreatedAt = now
			if e := r.AppendRevision(v); e != nil {
				return e
			}
		}
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &appointment}); e != nil {
			return e
		}

		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task}); e != nil {
			return e
		}
		run := domain.Run{ID: "RUN-001", TaskID: "T-001", MemberID: "M-001", Purpose: domain.RunPurposeExecute, State: domain.RunRunning, FilterPolicy: domain.FilterPolicy{Mode: "none"}, AuthorizationChangeID: "c", AuthorizationKey: "c/assign/t", TaskRevisionID: "REV-T-001-1", SpecRevision: 1, AppointmentRevisionID: "REV-A-001-1", LeaseEpoch: 1, ServiceGeneration: b.ServiceGeneration, CreatedAt: now}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &domain.Lease{TaskID: "T-001", RunID: "RUN-001", MemberID: "M-001", Epoch: 1, ServiceGeneration: b.ServiceGeneration, ExpiresAt: &expires}}); e != nil {
			return e
		}
		return r.AppendOutbox(domain.OutboxEvent{CauseID: "c/wakeup", Topic: domain.OutboxTopicRuntimeWakeup, EventType: "run.queued", AggregateType: "run", AggregateID: "RUN-001", Payload: domain.OutboxPayload{RunID: "RUN-001"}, CreatedAt: now})
	})
	schedulerMust(t, e)
	return b
}

// Read the normative fixtures verbatim, so changes to the documented protocol
// are exercised by the same byte-level collector tests.
func appendix(t *testing.T, section string) []byte {
	t.Helper()
	b, e := os.ReadFile("../../docs/EXECUTION_PLAN.md")
	schedulerMust(t, e)
	part := strings.SplitN(string(b), "### "+section+" ", 2)
	if len(part) != 2 {
		t.Fatal("missing appendix", section)
	}
	code := strings.SplitN(part[1], "```json", 2)
	return []byte(strings.TrimSpace(strings.SplitN(code[1], "```", 2)[0]))
}

type candidateFunc func(context.Context, domain.Candidate) (domain.CommitResult, error)

func (f candidateFunc) SubmitCandidate(ctx context.Context, c domain.Candidate) (domain.CommitResult, error) {
	return f(ctx, c)
}
func collectorSetup(t *testing.T) (*store.BootstrapResult, domain.RunSpec, RunDraftPaths, *store.FileObjects) {
	t.Helper()
	b := collectorDB(t)
	p, e := InitRunDraftDir(b.DB.DataDir(), "RUN-001")
	schedulerMust(t, e)
	o, e := store.NewObjectStore(b.DB.DataDir())
	schedulerMust(t, e)
	spec := domain.RunSpec{RunID: "RUN-001", Purpose: domain.RunPurposeExecute, DraftDir: p.RootDir, FilterPolicy: domain.FilterPolicy{Mode: "none"}, Fence: domain.Fence{RunID: "RUN-001", TaskID: "T-001", MemberID: "M-001", TaskRevisionID: "REV-T-001-1", SpecRevision: 1, AppointmentRevisionID: "REV-A-001-1", LeaseEpoch: 1, ServiceGeneration: 1}}
	writeSnapshotFile(t, p.OutDir, "result.json", string(appendix(t, "C.1")))
	writeSnapshotFile(t, p.OutDir, "report.md", "hello\n")
	return b, spec, p, o
}
func TestCollectFinalContract(t *testing.T) {
	for _, name := range []string{"without_deliver", "missing_report", "duplicate_key", "hash", "size", "epoch", "generation", "expired", "exit", "unconfirmed", "outside", "forged_root", "artifact", "bad_artifact"} {
		t.Run(name, func(t *testing.T) {
			b, s, p, o := collectorSetup(t)
			ctx := context.Background()
			raw := string(appendix(t, "C.1"))
			exit := 0
			out := domain.CLIOutput{ExitCode: &exit, Stop: domain.StopResult{ConfirmedStopped: true}}
			switch name {
			case "missing_report":
				schedulerMust(t, os.Remove(filepath.Join(p.OutDir, "report.md")))
			case "duplicate_key":
				raw = strings.Replace(raw, `"schema_version": 1`, `"schema_version": 1, "schema_version": 1`, 1)
			case "hash":
				raw = strings.ReplaceAll(raw, "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03", strings.Repeat("a", 64))
			case "size":
				raw = strings.Replace(raw, `"size": 6`, `"size": 7`, 1)
			case "epoch":
				raw = strings.Replace(raw, `"lease_epoch": 1`, `"lease_epoch": 2`, 1)
			case "generation":
				raw = strings.Replace(raw, `"service_generation": 1`, `"service_generation": 2`, 1)
			case "expired":
				_, e := b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
					a, e := r.Authority(domain.AuthorityQuery{TaskID: s.Fence.TaskID})
					if e != nil {
						return e
					}
					past := time.Now().Add(-time.Hour)
					a.Lease.ExpiresAt = &past
					return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: a.Lease})
				})
				schedulerMust(t, e)
			case "exit":
				exit = 1
			case "unconfirmed":
				out.Stop.ConfirmedStopped = false
			case "outside":
				raw = strings.Replace(raw, `"report.md"`, `"../report.md"`, 1)
			case "forged_root":
				p.RootDir = filepath.Join(t.TempDir(), "RUN-001")
				p.OutDir = filepath.Join(p.RootDir, "out")
				writeSnapshotFile(t, p.OutDir, "report.md", "hello\n")
			case "artifact", "bad_artifact":
				raw = strings.Replace(raw, `"artifacts": []`, `"artifacts": [{"path":"file.txt","sha256":"5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03","size":6,"media_type":"text/plain"}]`, 1)
				writeSnapshotFile(t, p.OutDir, "file.txt", "hello\n")
				if name == "bad_artifact" {
					writeSnapshotFile(t, p.OutDir, "file.txt", "wrong\n")
				}
			}
			writeSnapshotFile(t, p.OutDir, "result.json", raw)
			calls := 0
			submit := candidateFunc(func(ctx context.Context, c domain.Candidate) (domain.CommitResult, error) {
				return b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
					if e := r.CheckFence(s.Fence); e != nil {
						return e
					}
					calls++
					if c.Report.Object.Size != 6 || c.Report.Object.SHA256 != "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03" {
						t.Fatal(c.Report)
					}
					return nil
				})
			})
			_, e := CollectFinalResult(ctx, s, p, out, "", "", o, b.DB, submit)
			success := name == "without_deliver" || name == "artifact"
			if success {
				schedulerMust(t, e)
				if calls != 1 {
					t.Fatal(calls)
				}
			} else {
				if e == nil || calls != 0 {
					t.Fatalf("accepted invalid candidate: %v %d", e, calls)
				}
				schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
					run, e := r.Run(s.RunID)
					if e == nil && run.State != domain.RunUnknown {
						t.Fatal("side-effect run must require manual verification", run.State)
					}
					sub, e := r.SubmissionByRun(s.RunID)
					if sub != nil {
						t.Fatal("fake submission")
					}
					return e
				}))
				if _, e := os.Stat(filepath.Join(p.OutDir, "result.json")); e != nil {
					t.Fatal("lost diagnostic scene", e)
				}
			}
		})
	}
}
func TestCollectEventContract(t *testing.T) {
	b, s, p, _ := collectorSetup(t)
	ctx := context.Background()
	raw := string(appendix(t, "C.2"))
	writeSnapshotFile(t, p.EventsDir, "000002.json", strings.Replace(raw, `"seq": 1`, `"seq": 2`, 1))
	n, e := CollectEvents(ctx, s, p.EventsDir, 1, b.DB, nil, nil)
	schedulerMust(t, e)
	if n != 1 {
		t.Fatal("crossed missing sequence")
	}
	writeSnapshotFile(t, p.EventsDir, "000001.json", raw)
	for i := 0; i < 2; i++ {
		n, e = CollectEvents(ctx, s, p.EventsDir, 1, b.DB, nil, nil)
		schedulerMust(t, e)
		if n != 3 {
			t.Fatal(n)
		}
	}
	schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
		page, e := r.List(domain.ListQuery{Kind: domain.ListMessages, TaskID: s.Fence.TaskID, Limit: 100})
		if len(page.Messages) != 2 {
			t.Fatal("duplicate message", page)
		}
		return e
	}))
	for _, changed := range []string{raw + " ", "{broken"} {
		writeSnapshotFile(t, p.EventsDir, "000001.json", changed)
		_, e = CollectEvents(ctx, s, p.EventsDir, 1, b.DB, nil, nil)
		snapshotCode(t, e, domain.ErrIdempotencyConflict)
	}
}
func TestCollectEventRejectAndHelp(t *testing.T) {
	for _, name := range []string{"cross_member", "duplicate", "epoch", "generation", "help"} {
		t.Run(name, func(t *testing.T) {
			b, s, p, _ := collectorSetup(t)
			raw := string(appendix(t, "C.2"))
			calls, stops := 0, 0
			switch name {
			case "cross_member":
				raw = strings.Replace(raw, `"type": "admin"`, `"type": "member"`, 1)
			case "duplicate":
				raw = strings.Replace(raw, `"seq": 1`, `"seq": 1,"seq": 1`, 1)
			case "epoch":
				raw = strings.Replace(raw, `"lease_epoch": 1`, `"lease_epoch": 2`, 1)
			case "generation":
				raw = strings.Replace(raw, `"service_generation": 1`, `"service_generation": 2`, 1)
			case "help":
				raw = strings.Replace(raw, `"kind": "report"`, `"kind": "help_block"`, 1)
				raw = strings.Replace(raw, `"refs": []`, `"refs": [{"revision_id":"REV-T-001-1"}]`, 1)
			}
			writeSnapshotFile(t, p.EventsDir, "000001.json", raw)
			n, e := CollectEvents(context.Background(), s, p.EventsDir, 1, b.DB, func(ev domain.RunEvent) error {
				calls++
				if ev.Body == "" || len(ev.Refs) == 0 {
					t.Fatal(ev)
				}
				return nil
			}, func() error { stops++; return nil })
			if name == "help" {
				schedulerMust(t, e)
				if n != 2 || calls != 1 || stops != 1 {
					t.Fatal(n, calls, stops)
				}
			} else {
				if e == nil {
					t.Fatal("accepted invalid event")
				}
				if name == "cross_member" {
					snapshotCode(t, e, domain.ErrForbiddenCrossMember)
				}
			}
		})
	}
}
func TestInitDraftPaths(t *testing.T) {
	for _, id := range []domain.RunID{"../escape", "C:/escape", "a/b", "NUL", ""} {
		if _, e := InitRunDraftDir(t.TempDir(), id); e == nil {
			t.Fatal("accepted", id)
		}
	}
	p, e := InitRunDraftDir(t.TempDir(), "RUN-001")
	schedulerMust(t, e)
	for _, d := range []string{p.RootDir, p.InDir, p.OutDir, p.EventsDir} {
		if st, e := os.Stat(d); e != nil || !st.IsDir() {
			t.Fatal(d, e)
		}
	}
}

func TestCollectWorkdirFailurePreservesScene(t *testing.T) {
	for _, name := range []string{"filter_changed", "out_of_scope", "malformed"} {
		t.Run(name, func(t *testing.T) {
			b, s, p, o := collectorSetup(t)
			ctx := context.Background()
			root := t.TempDir()
			writeSnapshotFile(t, root, ".gitignore", "ignored\n")
			writeSnapshotFile(t, root, "code.txt", "before\n")
			policy := freezeTest(t, root, b.DB.DataDir(), SnapshotBudget{}, o)
			w0 := captureTest(t, root, policy, o)
			s.FilterPolicy = policy
			s.Fence.BindingVersion = 1
			s.Workdir = root
			s.FileScope = []string{"allowed.txt"}
			raw := strings.Replace(string(appendix(t, "C.1")), `"schema_version": 1`, `"schema_version": 1,"binding_version":1`, 1)
			switch name {
			case "filter_changed":
				writeSnapshotFile(t, root, ".gitignore", "different\n")
			case "out_of_scope":
				writeSnapshotFile(t, root, "code.txt", "after\n")
			case "malformed":
				raw = "{broken"
			}
			writeSnapshotFile(t, p.OutDir, "result.json", raw)
			var canonical string
			_, e := b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
				var e error
				canonical, e = (WorkdirLockManager{}).AcquireWorkdirLock(ctx, r, root, b.DB.DataDir(), s.RunID, s.Fence.LeaseEpoch, s.Fence.ServiceGeneration)
				return e
			})
			schedulerMust(t, e)
			zero := 0
			calls := 0
			_, e = CollectFinalResult(ctx, s, p, domain.CLIOutput{ExitCode: &zero, Stop: domain.StopResult{ConfirmedStopped: true}}, root, w0.ManifestHash, o, b.DB, candidateFunc(func(context.Context, domain.Candidate) (domain.CommitResult, error) {
				calls++
				return domain.CommitResult{}, nil
			}))
			if e == nil || calls != 0 {
				t.Fatal("accepted incomplete snapshot", e, calls)
			}
			schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
				run, e := r.Run(s.RunID)
				if e != nil {
					return e
				}
				lock, e := r.WorkdirLock(canonical)
				if e != nil {
					return e
				}
				if run.State != domain.RunUnknown || lock.RunID != run.ID || lock.ReleasedAt != nil {
					t.Fatal("unsafe retry or unlock", run, lock)
				}
				return nil
			}))
			if _, e := os.Stat(filepath.Join(root, "code.txt")); e != nil {
				t.Fatal("workdir removed", e)
			}
		})
	}
}
func TestDraftSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	alias := filepath.Join(root, "drafts")
	if e := os.Symlink(outside, alias); e != nil {
		t.Skipf("symlink unavailable: %v", e)
	}
	if _, e := InitRunDraftDir(root, "RUN-001"); e == nil {
		t.Fatal("accepted symlink")
	}
}

func TestCollectorReplacedFileHandle(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "report.md")
	writeSnapshotFile(t, root, "report.md", "hello\n")
	before, e := os.Lstat(path)
	schedulerMust(t, e)
	schedulerMust(t, os.Rename(path, filepath.Join(root, "retained-report.md")))
	writeSnapshotFile(t, root, "report.md", "hello\n")
	_, e = readStable(context.Background(), path, before, 50<<20, func(io.Reader) (string, error) { t.Fatal("read replacement using stale metadata"); return "", nil })
	snapshotCode(t, e, domain.ErrSnapshotAborted)
}

type auditedCollectorTx struct {
	store.TxStore
	codes []domain.ErrorCode
}
type auditedCollectorRepo struct {
	store.TxRepository
	codes *[]domain.ErrorCode
}

func (r auditedCollectorRepo) ApplyRuntime(m domain.RuntimeMutation) error {
	if e := r.TxRepository.ApplyRuntime(m); e != nil {
		return e
	}
	if m.RuntimeAudit != nil {
		*r.codes = append(*r.codes, m.RuntimeAudit.Details.Code)
	}
	return nil
}
func (s *auditedCollectorTx) Transact(ctx context.Context, c domain.CommandContext, f func(store.TxRepository) error) (domain.CommitResult, error) {
	var pending []domain.ErrorCode
	v, e := s.TxStore.Transact(ctx, c, func(r store.TxRepository) error { return f(auditedCollectorRepo{r, &pending}) })
	if e == nil {
		s.codes = append(s.codes, pending...)
	}
	return v, e
}
func TestCollectorRejectionsCommitAudit(t *testing.T) {
	for _, code := range []domain.ErrorCode{domain.ErrIdempotencyConflict, domain.ErrForbiddenCrossMember} {
		t.Run(string(code), func(t *testing.T) {
			b, s, p, _ := collectorSetup(t)
			tx := &auditedCollectorTx{TxStore: b.DB}
			raw := string(appendix(t, "C.2"))
			ctx := context.Background()
			if code == domain.ErrIdempotencyConflict {
				writeSnapshotFile(t, p.EventsDir, "000001.json", raw)
				_, e := CollectEvents(ctx, s, p.EventsDir, 1, tx, nil, nil)
				schedulerMust(t, e)
				raw += " "
			} else {
				raw = strings.Replace(raw, `"type": "admin"`, `"type": "member"`, 1)
			}
			writeSnapshotFile(t, p.EventsDir, "000001.json", raw)
			_, e := CollectEvents(ctx, s, p.EventsDir, 1, tx, nil, nil)
			snapshotCode(t, e, code)
			if len(tx.codes) != 1 || tx.codes[0] != code {
				t.Fatal("rejection audit did not commit", tx.codes)
			}
		})
	}
}

func TestCollectorBlocksCrossMemberRoutes(t *testing.T) {
	for name, replace := range map[string][2]string{
		"target_type": {`"type": "admin"`, `"type": "member"`},
		"target_id":   {`"id": "admin"`, `"id": "M-002"`},
		"member_id":   {`已完成材料整理，正在核对引用`, `请检查（@M-002）`},
		"handle":      {`已完成材料整理，正在核对引用`, `请转给 @reviewer`},
	} {
		t.Run(name, func(t *testing.T) {
			b, spec, paths, _ := collectorSetup(t)
			ctx := context.Background()
			_, err := b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
				other := domain.Member{ID: "M-002", Name: "reviewer", Harness: domain.HarnessCodex, Model: "fixed", Enabled: true, Version: 1}
				return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &other})
			})
			schedulerMust(t, err)
			tx := &auditedCollectorTx{TxStore: b.DB}
			raw := strings.Replace(string(appendix(t, "C.2")), replace[0], replace[1], 1)
			writeSnapshotFile(t, paths.EventsDir, "000001.json", raw)
			seq, err := CollectEvents(ctx, spec, paths.EventsDir, 1, tx, nil, nil)
			snapshotCode(t, err, domain.ErrForbiddenCrossMember)
			if seq != 1 || len(tx.codes) != 1 || tx.codes[0] != domain.ErrForbiddenCrossMember {
				t.Fatal(seq, tx.codes)
			}
			schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
				ev, e := r.RunEvent(spec.RunID, 1)
				schedulerMust(t, e)
				page, e := r.List(domain.ListQuery{Kind: domain.ListMessages, TaskID: spec.Fence.TaskID, Limit: 10})
				if ev != nil || len(page.Messages) != 0 {
					t.Fatal("rejected event or message was persisted", ev, page.Messages)
				}
				return e
			}))
		})
	}
}
