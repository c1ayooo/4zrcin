package project

import (
	"testing"
)

// The default is the manual one, turning the switch on survives a restart, and
// turning it back off does too. A trigger reads this at fire time, so a lost
// write would silently keep generating reports the operator had switched off.
func TestAutoReportSwitchPersists(t *testing.T) {
	root := t.TempDir()
	m, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.AutoReportOn() {
		t.Fatal("a new project reports automatically, want the manual default")
	}
	if err := p.SetAutoReport(true); err != nil {
		t.Fatal(err)
	}
	if !p.AutoReportOn() {
		t.Fatal("switch on after write = false")
	}

	m2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if !m2.Get(p.ID).AutoReportOn() {
		t.Fatal("switch on did not survive the restart")
	}

	if err := m2.Get(p.ID).SetAutoReport(false); err != nil {
		t.Fatal(err)
	}
	m3, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if m3.Get(p.ID).AutoReportOn() {
		t.Fatal("switch off did not survive the restart")
	}
}
