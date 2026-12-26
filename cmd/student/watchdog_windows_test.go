//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nexlab/internal/guard"
)

func TestHeartbeatAliveUsesAnyFreshFile(t *testing.T) {
	dir := t.TempDir()
	portable := guard.DefaultHeartbeatPath(filepath.Join(dir, "exe"))
	appData := guard.DefaultHeartbeatPath(filepath.Join(dir, "appdata"))
	paths := []string{portable, appData}

	now := time.Now()
	if heartbeatAlive(paths, now, guard.DefaultStaleAfter) {
		t.Fatal("missing heartbeat files must count as dead")
	}
	// Only the %AppData% copy is refreshed (non-portable install).
	if err := guard.WriteHeartbeat(appData, now); err != nil {
		t.Fatal(err)
	}
	if !heartbeatAlive(paths, now.Add(2*time.Second), guard.DefaultStaleAfter) {
		t.Fatal("fresh AppData heartbeat must count as alive")
	}
	if heartbeatAlive(paths, now.Add(guard.DefaultStaleAfter+time.Second), guard.DefaultStaleAfter) {
		t.Fatal("stale heartbeat must count as dead (suspended or frozen client)")
	}
	// The portable copy being fresh is enough too.
	if err := os.Remove(appData); err != nil {
		t.Fatal(err)
	}
	if err := guard.WriteHeartbeat(portable, now); err != nil {
		t.Fatal(err)
	}
	if !heartbeatAlive(paths, now.Add(2*time.Second), guard.DefaultStaleAfter) {
		t.Fatal("fresh exe-folder heartbeat must count as alive")
	}
}

func TestServiceSDDLsParseAndKeepStopFromAdministrators(t *testing.T) {
	for name, sddl := range map[string]string{
		"hardened": studentServiceSDDL,
		"default":  defaultServiceSDDL,
	} {
		sd, err := parseSDDL(sddl)
		if err != nil {
			t.Fatalf("%s SDDL does not parse: %v", name, err)
		}
		freeSD(sd)
	}
	// SYSTEM keeps full control; Administrators keep query + start + WRITE_DAC
	// (so -service uninstall can reset the DACL), so sc stop / sc delete /
	// sc config / services.msc / Task Manager 服务页 are refused.
	if !strings.Contains(studentServiceSDDL, "(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;SY)") {
		t.Fatalf("SYSTEM lost full control: %s", studentServiceSDDL)
	}
	if !strings.Contains(studentServiceSDDL, "(A;;CCLCSWRPLOCRRCWD;;;BA)") {
		t.Fatalf("Administrators rights changed: %s", studentServiceSDDL)
	}
	for _, right := range []string{"WP", "DT", "DC", "DCR", "WO"} {
		ba := strings.Index(studentServiceSDDL, ";;;BA)")
		if ba < 0 {
			t.Fatal("no Administrators ACE")
		}
		aceStart := strings.LastIndex(studentServiceSDDL[:ba], "(")
		if strings.Contains(studentServiceSDDL[aceStart:ba], right) {
			t.Fatalf("Administrators ACE still grants %s: %s", right, studentServiceSDDL[aceStart:ba])
		}
	}
}
