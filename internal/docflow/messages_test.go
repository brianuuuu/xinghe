package docflow

import (
	"context"
	"database/sql"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func inquiryFixture(t *testing.T) (*Service, *store.DB, InquireTaskRequest) {
	t.Helper()
	s, db := fixture(t)
	m, ap := assignedMember(t, s)
	pub, err := s.PublishManualTask(context.Background(), cmd("publish"), request())
	require(t, err)
	return s, db, InquireTaskRequest{TaskID: domain.TaskID(pub.EntityID), Mode: "static", MemberID: m.ID, AppointmentRevisionID: ap}
}

func routingAuditCount(t *testing.T, db *store.DB, task domain.TaskID, action string, code domain.ErrorCode) int {
	t.Helper()
	path := filepath.ToSlash(filepath.Join(db.DataDir(), "runtime.sqlite"))
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	reader, err := sql.Open("sqlite", dsn.String())
	require(t, err)
	defer reader.Close()
	var n int
	require(t, reader.QueryRow("SELECT count(*) FROM runtime_audit WHERE subject_id=? AND action=? AND json_extract(details_json,'$.code')=?", task, action, code).Scan(&n))
	return n
}

func TestStaticInquiryAnyStateAndReplay(t *testing.T) {
	s, db, req := inquiryFixture(t)
	ctx := context.Background()
	delivered := "latest progress"
	for i, state := range []domain.BusinessState{domain.BusinessPublished, domain.BusinessSubmitted, domain.BusinessReviewing, domain.BusinessNeedsRevision, domain.BusinessAwaitingAcceptance, domain.BusinessAccepted, domain.BusinessCancelled} {
		setActionState(t, db, req.TaskID, func(task *domain.Task) {
			task.BusinessState = state
			task.BlockReason = "need reference"
			task.ClarificationPending = true
		})
		if i == 0 {
			deliveryMutate(t, db, func(r store.TxRepository) error {
				now := time.Now().UTC()
				// IDs deliberately sort independently of timestamps.
				for j, id := range []domain.MessageID{"zzz-old", "aaa-new"} {
					body := "old progress"
					if j == 1 {
						body = delivered
					}
					m := domain.Message{ID: id, TaskID: req.TaskID, SenderType: domain.SenderTypeMember, SenderID: string(req.MemberID), TargetType: domain.TargetTypeAdmin, TargetID: "admin", Report: domain.ReportProgress, Body: body, CreatedAt: now.Add(time.Duration(j) * time.Nanosecond)}
					if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &m}); err != nil {
						return err
					}
				}
				return nil
			})
		}
		got, err := s.InquireTask(ctx, adminAction("static-"+string(state)), req)
		require(t, err)
		if got.RunID != "" || got.MessageID == "" || got.ChangeID == "" || got.Summary.BusinessState != state || got.Summary.CurrentRevision != 1 || got.Summary.SpecRevision != 1 || !got.Summary.ClarificationPending || got.Summary.BlockReason != "need reference" || got.Summary.LatestProgress.Body != delivered {
			t.Fatal(got, got.Summary)
		}
	}
	replay, err := s.InquireTask(ctx, adminAction("static-published"), req)
	require(t, err)
	if replay.Summary.BusinessState != domain.BusinessPublished || !strings.Contains(replay.Summary.Text, delivered) {
		t.Fatal("replay did not retain the original observation", replay.Summary)
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskID: req.TaskID})
		if a.Lease != nil || a.Task.CurrentRevision != 1 {
			t.Fatal(a)
		}
		return e
	}))
	runs, err := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, TaskID: req.TaskID, Limit: 10})
	require(t, err)
	wakeups, err := db.ReadAfter(ctx, domain.ConsumerRuntimeWakeup, 0, 100)
	require(t, err)
	if len(runs.Runs) != 0 || len(wakeups) != 0 {
		t.Fatal("static inquiry woke a run")
	}
}

func TestWakeInquiryGateAndReplay(t *testing.T) {
	s, db, req := inquiryFixture(t)
	ctx := context.Background()
	req.Mode, req.ExpectedRevision, req.ExpectedSpecRevision = "wake", 1, 1
	for _, tc := range []struct {
		name string
		edit func(*InquireTaskRequest)
		code domain.ErrorCode
	}{
		{"missing revision", func(r *InquireTaskRequest) { r.ExpectedRevision = 0 }, domain.ErrPreconditionRequired},
		{"missing spec", func(r *InquireTaskRequest) { r.ExpectedSpecRevision = 0 }, domain.ErrPreconditionRequired},
		{"stale spec", func(r *InquireTaskRequest) { r.ExpectedSpecRevision = 2 }, domain.ErrVersionConflict},
		{"missing appointment", func(r *InquireTaskRequest) { r.AppointmentRevisionID = "" }, domain.ErrInvalidRequest},
		{"wrong appointment type", func(r *InquireTaskRequest) { r.AppointmentRevisionID = "REV-SEED-PROJECT-INBOX-1" }, domain.ErrInvalidRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := req
			tc.edit(&bad)
			_, err := s.InquireTask(ctx, adminAction(tc.name), bad)
			wantCode(t, err, tc.code)
		})
	}
	setActionState(t, db, req.TaskID, func(task *domain.Task) { task.BusinessState = domain.BusinessCancelled })
	_, err := s.InquireTask(ctx, adminAction("terminal"), req)
	wantCode(t, err, domain.ErrInvalidTransition)
	setActionState(t, db, req.TaskID, func(task *domain.Task) { task.BusinessState = domain.BusinessPublished })
	pool := domain.QuotaPool{ID: "inquire-pool", Name: "pool", Provider: "provider", Kind: domain.QuotaPoolKindBudget, Unit: "token", Measurement: domain.QuotaMeasurementUnknown, Version: 1}
	deliveryMutate(t, db, func(r store.TxRepository) error {
		if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateQuotaPool, QuotaPool: &pool}); err != nil {
			return err
		}
		a, err := r.Authority(domain.AuthorityQuery{MemberID: req.MemberID})
		if err != nil {
			return err
		}
		a.Member.QuotaPoolID = pool.ID
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: a.Member})
	})
	_, err = s.InquireTask(ctx, adminAction("quota"), req)
	wantCode(t, err, domain.ErrQuotaUnknown)
	tokens := float64(10)
	pool.Measurement, pool.UsedValue, pool.LimitValue, pool.Version = domain.QuotaMeasurementCalibrated, &tokens, &tokens, 2
	deliveryMutate(t, db, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateQuotaPool, QuotaPool: &pool})
	})
	req.UnknownQuotaAck = true
	_, err = s.InquireTask(ctx, adminAction("exhausted"), req)
	wantCode(t, err, domain.ErrQuotaExceeded)
	pool.Measurement, pool.UsedValue, pool.LimitValue, pool.Version = domain.QuotaMeasurementUnknown, nil, nil, 3
	deliveryMutate(t, db, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateQuotaPool, QuotaPool: &pool})
	})
	before := actionHead(t, s, req.TaskID)
	got, err := s.InquireTask(ctx, adminAction("wake"), req)
	require(t, err)
	replay, err := s.InquireTask(ctx, adminAction("wake"), req)
	require(t, err)
	if !reflect.DeepEqual(replay, got) || got.MessageID == "" || got.Summary.LatestRunState != domain.RunQueued {
		t.Fatal(got, replay)
	}
	_, err = s.InquireTask(ctx, adminAction("conflict"), req)
	wantCode(t, err, domain.ErrInvalidTransition)
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, err := r.Run(got.RunID)
		if err != nil {
			return err
		}
		if run.Purpose != domain.RunPurposeInquire || run.FilterPolicy.Mode != "none" || run.AuthorizationKey != string(got.ChangeID)+"/inquire_wake/"+string(req.TaskID) || run.LeaseEpoch != 1 {
			t.Fatal(run)
		}
		run.State = domain.RunUnknown
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	_, err = s.InquireTask(ctx, adminAction("unknown"), req)
	wantCode(t, err, domain.ErrRunUnknown)
	after := actionHead(t, s, req.TaskID)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("inquiry changed task", before, after)
	}
	runs, err := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, TaskID: req.TaskID, Limit: 10})
	require(t, err)
	if len(runs.Runs) != 1 {
		t.Fatal(runs)
	}
	var causes = map[string]bool{}
	for _, consumer := range []domain.Consumer{domain.ConsumerRuntimeWakeup, domain.ConsumerSSE, domain.ConsumerExporter} {
		events, err := db.ReadAfter(ctx, consumer, 0, 100)
		require(t, err)
		for _, ev := range events {
			if ev.Payload.ChangeID == got.ChangeID {
				causes[ev.CauseID] = true
			}
		}
	}
	if len(causes) != 3 {
		t.Fatal(causes)
	}
}

func TestWakeInquiryWithDifferentMemberPreservesActiveSubmission(t *testing.T) {
	s, db, candidate := deliveryFixture(t, false)
	ctx := context.Background()
	delivery, err := s.SubmitCandidate(ctx, candidate)
	require(t, err)
	member, err := s.CreateMember(ctx, cmd("inquiry-member"), domain.Member{Name: "reviewer", Harness: domain.HarnessCodex, Model: "fixed", Enabled: true})
	require(t, err)
	mid := domain.MemberID(member.EntityID)
	original, err := s.ReadRevision(ctx, candidate.AppointmentRevisionID)
	require(t, err)
	appt, err := s.CreateAppointment(ctx, cmd("inquiry-appointment"), domain.Appointment{MemberID: mid, RoleRevisionID: original.Structured.Appointment.RoleRevisionID})
	require(t, err)
	head := actionHead(t, s, candidate.TaskID)
	req := InquireTaskRequest{TaskID: head.ID, MemberID: mid, Mode: "wake", ExpectedRevision: head.CurrentRevision, ExpectedSpecRevision: head.SpecRevision}
	_, err = s.InquireTask(ctx, adminAction("missing-other"), req)
	wantCode(t, err, domain.ErrInvalidRequest)
	req.AppointmentRevisionID = candidate.AppointmentRevisionID
	_, err = s.InquireTask(ctx, adminAction("foreign-appointment"), req)
	wantCode(t, err, domain.ErrInvalidRequest)
	req.AppointmentRevisionID = appt.RevisionIDs[0]
	a, _, err := s.GetAppointment(ctx, domain.AppointmentID(appt.EntityID))
	require(t, err)
	now := time.Now().UTC()
	a.RevokedAt = &now
	deliveryMutate(t, db, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &a})
	})
	_, err = s.InquireTask(ctx, adminAction("revoked"), req)
	wantCode(t, err, domain.ErrInvalidTransition)
	a.RevokedAt = nil
	deliveryMutate(t, db, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &a})
	})
	got, err := s.InquireTask(ctx, adminAction("other"), req)
	require(t, err)
	if got.Summary.ActiveSubmissionID != delivery.SubmissionID || got.Summary.BusinessState != domain.BusinessSubmitted || !reflect.DeepEqual(head, actionHead(t, s, head.ID)) {
		t.Fatal(got.Summary)
	}
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, err := r.Run(got.RunID)
		if err != nil {
			return err
		}
		return r.CheckFence(domain.Fence{TaskID: head.ID, RunID: run.ID, MemberID: mid, TaskRevisionID: head.CurrentRevisionID, SpecRevision: head.SpecRevision, AppointmentRevisionID: req.AppointmentRevisionID, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration})
	})
}

func TestSendMessageVersionAndRoutingGates(t *testing.T) {
	s, db, req := inquiryFixture(t)
	ctx := context.Background()
	base := SendMessageRequest{TaskID: req.TaskID, TargetMemberID: req.MemberID, ExpectedRevision: 1, ExpectedSpecRevision: 1, AppointmentRevisionID: req.AppointmentRevisionID}
	for _, kind := range []domain.DirectiveKind{domain.DirectiveAssign, domain.DirectiveInquireWake, domain.DirectiveSupplement, domain.DirectiveReturn, domain.DirectiveCancel} {
		t.Run(string(kind), func(t *testing.T) {
			msg := base
			msg.Directive = kind
			msg.ExpectedRevision = 0
			_, err := s.SendMessage(ctx, adminAction("missing-"+string(kind)), msg)
			wantCode(t, err, domain.ErrPreconditionRequired)
			msg.ExpectedRevision, msg.ExpectedSpecRevision = 1, 0
			_, err = s.SendMessage(ctx, adminAction("missing-spec-"+string(kind)), msg)
			wantCode(t, err, domain.ErrPreconditionRequired)
			msg.ExpectedSpecRevision = 2
			msg.Reason = "reason"
			_, err = s.SendMessage(ctx, adminAction("stale-"+string(kind)), msg)
			wantCode(t, err, domain.ErrVersionConflict)
		})
	}
	base.Directive = domain.DirectiveInquireStatic
	for _, sender := range []domain.SenderType{domain.SenderTypeMember, domain.SenderTypeSystem} {
		bad := base
		bad.SenderType = sender
		_, err := s.SendMessage(ctx, adminAction("impersonate-"+string(sender)), bad)
		wantCode(t, err, domain.ErrForbidden)
	}
	if n := routingAuditCount(t, db, req.TaskID, "sender_impersonation_blocked", domain.ErrForbidden); n != 2 {
		t.Fatal(n)
	}
	base.Body = "请转给（@reviewer）"
	_, err := s.SendMessage(ctx, adminAction("bad-body"), base)
	wantCode(t, err, domain.ErrForbiddenCrossMember)
	base.Body, base.TargetType = "", domain.TargetTypeAdmin
	_, err = s.SendMessage(ctx, adminAction("bad-target"), base)
	wantCode(t, err, domain.ErrForbiddenCrossMember)
	if n := routingAuditCount(t, db, req.TaskID, "cross_member_blocked", domain.ErrForbiddenCrossMember); n != 2 {
		t.Fatal(n)
	}
}

func TestInquiryCannotDeliverAndDeliveryRouting(t *testing.T) {
	for _, kind := range []string{"inquire", "summary", "report", "help"} {
		t.Run(kind, func(t *testing.T) {
			s, db, candidate := deliveryFixture(t, false)
			ctx := context.Background()
			if kind == "inquire" {
				deliveryMutate(t, db, func(r store.TxRepository) error {
					run, err := r.Run(candidate.RunID)
					if err != nil {
						return err
					}
					run.State = domain.RunExited
					return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
				})
				task := actionHead(t, s, candidate.TaskID)
				got, err := s.InquireTask(ctx, adminAction("wake"), InquireTaskRequest{TaskID: task.ID, Mode: "wake", MemberID: task.OwnerMemberID, ExpectedRevision: task.CurrentRevision, ExpectedSpecRevision: task.SpecRevision})
				require(t, err)
				candidate.RunID = got.RunID
				candidate.LeaseEpoch++
				_, err = s.SubmitCandidate(ctx, candidate)
				wantCode(t, err, domain.ErrInvalidTransition)
			} else {
				var err error
				switch kind {
				case "summary":
					candidate.Summary = "@M-002"
					_, err = s.SubmitCandidate(ctx, candidate)
				case "report":
					report := "请交给（@reviewer）"
					obj, e := s.objects.PutVerified(ctx, strings.NewReader(report), domain.ObjectExpectation{SHA256: hash(report), Size: int64(len(report)), MediaType: "text/markdown"})
					require(t, e)
					candidate.Report.Object = obj
					_, err = s.SubmitCandidate(ctx, candidate)
				case "help":
					ev := domain.RunEvent{RunID: candidate.RunID, TaskID: candidate.TaskID, MemberID: candidate.MemberID, LeaseEpoch: candidate.LeaseEpoch, ServiceGeneration: candidate.ServiceGeneration, Kind: domain.ReportHelpBlock, TargetType: domain.TargetTypeAdmin, TargetID: "admin", Seq: 1, Body: "@reviewer", ContentSHA256: hash("help"), Refs: []domain.FixedRef{{RevisionID: candidate.TaskRevisionID}}}
					err = s.RecordHelpBlock(ctx, ev)
				}
				wantCode(t, err, domain.ErrForbiddenCrossMember)
				if n := routingAuditCount(t, db, candidate.TaskID, "cross_member_blocked", domain.ErrForbiddenCrossMember); n != 1 {
					t.Fatal(n)
				}
			}
			page, err := s.List(ctx, domain.ListQuery{Kind: domain.ListSubmissions, TaskID: candidate.TaskID, Limit: 10})
			require(t, err)
			if len(page.Submissions) != 0 {
				t.Fatal(page)
			}
		})
	}
}
