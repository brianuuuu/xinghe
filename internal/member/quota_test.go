package member

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func requireQuotaCode(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	if code == "" && err == nil {
		return
	}
	var app *domain.AppError
	if code == "" || !errors.As(err, &app) || app.Code != code {
		t.Fatalf("got %v, want %q", err, code)
	}
}

func unknownPool() domain.QuotaPool {
	return domain.QuotaPool{ID: "pool", Name: "shared", Kind: domain.QuotaPoolKindBudget, Unit: "token", Measurement: domain.QuotaMeasurementUnknown, Version: 1}
}

func TestCheckPoolEligibility(t *testing.T) {
	pool := unknownPool()
	requireQuotaCode(t, ValidateNewQuotaPool(pool), "")
	requireQuotaCode(t, CheckPoolEligibility(pool, 0, 1, false), domain.ErrQuotaUnknown)
	requireQuotaCode(t, CheckPoolEligibility(pool, 0, 1, true), "")
	if pool.LimitValue != nil || pool.UsedValue != nil {
		t.Fatalf("unknown values replaced: %+v", pool)
	}
	used, limit := 2.0, 6.0
	pool.UsedValue, pool.LimitValue, pool.Measurement = &used, &limit, domain.QuotaMeasurementReported
	requireQuotaCode(t, CheckPoolEligibility(pool, 3, 2, true), domain.ErrQuotaExceeded)
	requireQuotaCode(t, CheckPoolEligibility(pool, 3, 1, false), "")
	pool.Archived = true
	requireQuotaCode(t, CheckPoolEligibility(pool, 0, 1, true), domain.ErrInvalidTransition)
}

func TestApplyUsageRecord(t *testing.T) {
	pool := unknownPool()
	amount := 2.0
	report := domain.UsageRecord{PoolID: pool.ID, Unit: pool.Unit, Kind: domain.UsageRecordKindReport, Amount: &amount}
	for _, want := range []float64{2, 4} {
		got, err := ApplyUsageRecord(pool, report)
		requireQuotaCode(t, err, "")
		if got.UsedValue == nil || *got.UsedValue != want || got.LimitValue != nil || got.Measurement != domain.QuotaMeasurementReported || got.Version != pool.Version+1 {
			t.Fatalf("want reported usage %v, got %+v", want, got)
		}
		pool = got
	}
	estimate := report
	estimate.Kind = domain.UsageRecordKindEstimate
	for _, measurement := range []domain.QuotaMeasurement{domain.QuotaMeasurementReported, domain.QuotaMeasurementCalibrated} {
		pool.Measurement = measurement
		got, err := ApplyUsageRecord(pool, estimate)
		requireQuotaCode(t, err, "")
		if !reflect.DeepEqual(got, pool) {
			t.Fatalf("estimate changed %s pool: %+v", measurement, got)
		}
	}
}

func TestBuildCalibration(t *testing.T) {
	pool := unknownPool()
	amount := 3.0
	now := time.Date(2026, 12, 2, 1, 2, 3, 0, time.UTC)
	reset := now.Add(time.Hour)
	req := CalibrationInput{UsedValue: &amount, Unit: pool.Unit, ResetAt: &reset}
	_, _, err := BuildCalibration(pool, req, now)
	requireQuotaCode(t, err, domain.ErrInvalidRequest)
	req.Evidence = []domain.FixedRef{{RevisionID: "REV-evidence"}}
	calibrated, record, err := BuildCalibration(pool, req, now)
	requireQuotaCode(t, err, "")
	if calibrated.UsedValue == nil || *calibrated.UsedValue != amount || calibrated.LimitValue != nil ||
		calibrated.Measurement != domain.QuotaMeasurementCalibrated || calibrated.Version != pool.Version+1 ||
		calibrated.CalibratedAt == nil || !calibrated.CalibratedAt.Equal(now) || calibrated.ResetAt == nil || !calibrated.ResetAt.Equal(reset) {
		t.Fatalf("unexpected calibrated pool: %+v", calibrated)
	}
	wantRecord := domain.UsageRecord{PoolID: pool.ID, Kind: domain.UsageRecordKindCalibration, Amount: &amount, Unit: pool.Unit, Evidence: req.Evidence, CreatedAt: now}
	if !reflect.DeepEqual(record, wantRecord) {
		t.Fatalf("unexpected calibration record: %+v", record)
	}
	req.UsedValue = nil
	unknown, clearRecord, err := BuildCalibration(calibrated, req, now.Add(time.Minute))
	requireQuotaCode(t, err, "")
	if unknown.UsedValue != nil || unknown.LimitValue != nil || unknown.Measurement != domain.QuotaMeasurementUnknown ||
		unknown.Version != calibrated.Version+1 || clearRecord.Amount != nil || clearRecord.Kind != domain.UsageRecordKindCalibration ||
		!reflect.DeepEqual(record, wantRecord) {
		t.Fatalf("clear calibration changed history or replaced nulls: %+v %+v %+v", unknown, clearRecord, record)
	}
}
