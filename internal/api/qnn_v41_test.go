package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQNNStatusStates(t *testing.T) {
	dir := t.TempDir()
	st := qnnStatusForDir(dir)
	if st["status"] != "absent" || st["detected"] != false {
		t.Fatalf("empty dir: %v", st)
	}
	qnnDir := filepath.Join(dir, "runtime", "qnn")
	if err := os.MkdirAll(qnnDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(qnnDir, "genie-t2t-run"), []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st = qnnStatusForDir(dir)
	if st["status"] != "present_unprobed" || st["detected"] != true {
		t.Fatalf("with bin, no marker: %v", st)
	}
	if err := os.WriteFile(filepath.Join(qnnDir, ".cognos-qnn-probed"), []byte(filepath.Join(qnnDir, "genie-t2t-run")), 0o600); err != nil {
		t.Fatal(err)
	}
	st = qnnStatusForDir(dir)
	if st["status"] != "present_probed" {
		t.Fatalf("with marker: %v", st)
	}
	note, _ := st["note"].(string)
	if note == "" {
		t.Fatal("note must explain presence ≠ acceleration")
	}
	// System lib presence alone (no Genie bin) must NOT flip status.
	dir2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir2, "runtime", "qnn"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "runtime", "qnn", "libQnnHtp.so"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	st2 := qnnStatusForDir(dir2)
	if st2["lib_qnn_htp"] != true {
		t.Fatalf("lib not reported: %v", st2)
	}
	if st2["status"] == "present_probed" {
		t.Fatalf("lib alone must never read probed: %v", st2)
	}
}
