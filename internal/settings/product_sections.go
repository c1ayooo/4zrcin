package settings

import "github.com/c1ayooo/4zrcin/internal/scope"

// 4z fork-owned. The product sections of the console's settings file and view.
//
// The kernel's settings.go carries only the struct fields and two one-line calls
// (preserveProductSections in Save, enrichView in View); every section's type,
// validation and accessor lives in fork-owned files of this package.

// preserveProductSections keeps the console-owned product sections when a save
// carries none of them. The usual console save edits the model only; a nil
// section on that path means "not in this request", never "remove it".
func (s *Store) preserveProductSections(f *File) {
	s.mu.RLock()
	stored := s.f
	s.mu.RUnlock()
	if f.Route == nil {
		f.Route = stored.Route
	}
	if f.RuleSource == nil {
		f.RuleSource = stored.RuleSource
	}
	if f.KBSource == nil {
		f.KBSource = stored.KBSource
	}
	if f.OtelEnv == nil {
		f.OtelEnv = stored.OtelEnv
	}
	if f.Fence == nil {
		f.Fence = stored.Fence
	}
}

// FenceConfig is the instance red lines (internal/scope). Aliased here so the
// kernel's File can name it without importing the product package.
type FenceConfig = scope.FenceConfig

// enrichView adds the product sections to the kernel's settings view.
func (s *Store) enrichView(v *View) {
	v.RouteManaged = s.RouteManaged()
	if env := s.OtelEnv(); len(env) > 0 {
		v.OtelEnv = env
	}
	if tools := s.OptionalTools(); len(tools) > 0 {
		v.OptionalTools = tools
	}
	v.OptionalToolsAll = OptionalToolsRegistry
}
