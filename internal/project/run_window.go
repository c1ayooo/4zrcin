package project

// 4z fork-owned. The engagement's daily run window (4zcontrol/runwindow): the
// field is one entry in project.go's Manifest; its validated read and its
// persisted write are here.

import "github.com/c1ayooo/4zcontrol/runwindow"

// RunWindowSchedule is the armed form of the stored window: what the runtime
// judges the clock against. Both results nil means the engagement has no
// window. An error means the stored config does not validate (a hand-edited
// manifest): the caller treats that as unrestricted and says so in its log,
// instead of refusing the project.
func (p *Project) RunWindowSchedule() (*runwindow.Schedule, error) {
	p.mu.RLock()
	cfg := p.RunWindow
	p.mu.RUnlock()
	if cfg == nil {
		return nil, nil
	}
	schedule, err := runwindow.Validate(*cfg)
	if err != nil {
		return nil, err
	}
	return &schedule, nil
}

// RunWindowConfig is the stored config as the manifest holds it; nil means no
// window. It is not re-validated here: the settings route returns it for the
// console to edit, and the console shows what is stored even when a
// hand-edited value is not what the runtime armed.
func (p *Project) RunWindowConfig() *runwindow.Config {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.RunWindow == nil {
		return nil
	}
	cfg := *p.RunWindow
	return &cfg
}

// SetRunWindow persists the engagement's daily run window; nil clears it. The
// caller (the settings route) has already run runwindow.Validate — a 400 keeps
// the previous window untouched, so this setter only persists what passed. A
// failed write rolls the field back so the manifest never disagrees with disk.
func (p *Project) SetRunWindow(cfg *runwindow.Config) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.RunWindow
	p.RunWindow = cfg
	return p.writeOrRestore(func() { p.RunWindow = before })
}
