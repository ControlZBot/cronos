package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cognos/internal/agent"
	"cognos/internal/store"
)

func TestPairingFlow(t *testing.T) {
	ts, tok := newTestServer(t)
	code, bodyB := doReq(t, "POST", ts.URL+"/api/v1/pairing/code", tok, jsonBody(map[string]any{}))
	if code != 201 {
		t.Fatalf("mint code: %d %s", code, bodyB)
	}
	var mint struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(bodyB, &mint); err != nil || len(mint.Code) != 6 {
		t.Fatalf("minted code malformed: %q err=%v", mint.Code, err)
	}
	wrong := "000000"
	if mint.Code == wrong {
		wrong = "111111"
	}
	bad, _ := doReq(t, "POST", ts.URL+"/api/v1/pairing/redeem", "", jsonBody(map[string]any{"code": wrong, "label": "x"}))
	if bad == 201 {
		t.Fatal("wrong code accepted")
	}
	code2, body2 := doReq(t, "POST", ts.URL+"/api/v1/pairing/redeem", "", jsonBody(map[string]any{"code": mint.Code, "label": "tablet"}))
	if code2 != 201 {
		t.Fatalf("redeem: %d %s", code2, body2)
	}
	var red struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body2, &red); err != nil || !strings.HasPrefix(red.Token, "cog_") {
		t.Fatalf("device token malformed: %+v err=%v", red, err)
	}
	code3, _ := doReq(t, "POST", ts.URL+"/api/v1/pairing/redeem", "", jsonBody(map[string]any{"code": mint.Code, "label": "again"}))
	if code3 == 201 {
		t.Fatal("code redeemed twice")
	}
	codeOK, _ := doReq(t, "GET", ts.URL+"/api/v1/stats", red.Token, nil)
	if codeOK != 200 {
		t.Fatalf("device token rejected: %d", codeOK)
	}
	code4, _ := doReq(t, "DELETE", ts.URL+"/api/v1/pairing/revoke?index=0", tok, nil)
	if code4 != 200 {
		t.Fatalf("revoke: %d", code4)
	}
	codeDead, _ := doReq(t, "GET", ts.URL+"/api/v1/stats", red.Token, nil)
	if codeDead != 401 {
		t.Fatalf("revoked token still accepted: %d", codeDead)
	}
}

func TestEnergyGateDefersHeavyJobs(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ran := 0
	now := time.Now()
	jid, err := db.CreateJob(store.Job{
		Name: "heavyjob", ScheduleKind: "interval", ScheduleExpr: "1m",
		Action: "consolidate", Enabled: true, NextRunAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = jid
	sched := &agent.Scheduler{
		DB: db,
		Actions: map[string]func(context.Context) error{
			"consolidate": func(_ context.Context) error { ran++; return nil },
		},
		EnergyFn: func() (agent.EnergyPolicy, int, bool, float64, bool) {
			return agent.EnergyPolicy{MinBatteryPct: 30}, 12, true, 40, true
		},
	}
	sched.Tick(context.Background())
	if ran != 0 {
		t.Fatalf("heavy job ran below battery floor (ran=%d)", ran)
	}
	jobs, _ := db.ListJobs()
	if len(jobs) != 1 || jobs[0].LastStatus != "deferred" {
		t.Fatalf("job not recorded deferred: %+v", jobs)
	}
	sched.EnergyFn = func() (agent.EnergyPolicy, int, bool, float64, bool) {
		return agent.EnergyPolicy{MinBatteryPct: 30}, 80, true, 40, true
	}
	_ = db.MarkJobRun(jobs[0].ID, now.Add(-time.Minute), "deferred", "energy")
	sched.Tick(context.Background())
	if ran != 1 {
		t.Fatalf("heavy job did not run with sufficient battery (ran=%d)", ran)
	}
}
