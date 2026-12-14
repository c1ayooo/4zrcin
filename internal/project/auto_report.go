package project

// 4z fork-owned. The engagement's automatic-report switch: the field is one
// entry in project.go's Manifest, its read and its persisted write are here.

// AutoReportOn reports whether this engagement generates reports on its own at
// the two trigger points (a recorded vulnerability, the goals being met). The
// read happens at the trigger, so flipping the switch takes effect on the next
// trigger without a restart.
func (p *Project) AutoReportOn() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.AutoReport
}

// SetAutoReport persists the switch. A failed write rolls the field back so
// the toggle cannot claim a state the manifest does not hold.
func (p *Project) SetAutoReport(on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.AutoReport
	p.AutoReport = on
	return p.writeOrRestore(func() { p.AutoReport = before })
}
