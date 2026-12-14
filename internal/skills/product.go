package skills

// 4z fork-owned. The engagement skills this product ships beside the kernel's
// three (collaborate, commander, zrcin-report): optional methodology content an
// intent selects by name through its skills field. They are embedded here and
// not under assets/, so the kernel's own shipped set (Names) stays exactly
// upstream's; prepareSkills materialises them beside it at startup.

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed product-assets
var productAssets embed.FS

// ProductNames lists the product-shipped skill names, sorted.
func ProductNames() []string {
	var out []string
	entries, err := productAssets.ReadDir("product-assets")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// IsBuiltinName reports whether the binary ships a skill under this name: the
// kernel's set or the product's.
func IsBuiltinName(name string) bool {
	for _, builtin := range append(Names(), ProductNames()...) {
		if builtin == name {
			return true
		}
	}
	return false
}

// EnsureProduct materialises the product skills under dir/<name>/SKILL.md. A
// file is rewritten only when its content differs, the rule Ensure follows, so
// a restart does not churn the disk.
func EnsureProduct(dir string) error {
	return fs.WalkDir(productAssets, "product-assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := productAssets.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(p), "product-assets/")
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if cur, err := os.ReadFile(dst); err == nil && string(cur) == string(data) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}
