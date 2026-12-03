package settings

// The recon sources' proxy (`recon.proxy` in the harness document): where the
// passive source requests egress when the operator fills the field in. Empty
// means direct. The URL may carry credentials, so the API view masks the
// userinfo to `***` and a save that sends the mask back keeps the stored
// credentials — the console edits the host without ever echoing (or
// clobbering) the secret part.
//
// Both directions work on the raw string, not on url.URL.String(): the
// encoder percent-escapes the mask's asterisks (`%2A%2A%2A`) and would
// re-encode stored credentials besides, so masking and merging splice the
// userinfo segment in place and leave every other byte verbatim.

import (
	"fmt"
	"net/url"
	"strings"
)

// proxyMask is the userinfo placeholder MaskProxyCredentials writes and
// ApplyProxyUpdate keeps. `*` is a legal userinfo character, so the masked
// form is itself a parseable URL the operator can see and partially edit.
const proxyMask = "***"

// MaskProxyCredentials renders a proxy URL for the console: any userinfo
// becomes `***`, everything else stays byte-for-byte. An unparseable URL is
// returned as-is — the validator names the problem instead of the masker
// guessing.
func MaskProxyCredentials(raw string) string {
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err != nil || u.User == nil {
		return raw
	}
	return replaceUserinfo(raw, proxyMask)
}

// ApplyProxyUpdate merges a console proxy edit into the stored one. Empty
// clears (direct egress). A masked userinfo keeps the stored credentials so
// the host or port can change without retyping them; a mask with nothing
// stored behind it is an error, not a silent strip — dropping the userinfo
// would quietly point the proxy at an open endpoint.
func ApplyProxyUpdate(stored, in string) (string, error) {
	in = strings.TrimSpace(in)
	if in == "" {
		return "", nil
	}
	u, err := url.Parse(in)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("proxy 不是合法地址：%q", in)
	}
	// The mask is compared against the raw userinfo: url.Userinfo.String()
	// escapes the asterisks, so the parsed form never equals the mask.
	if start, end, ok := userinfoSpan(in); !ok || in[start:end] != proxyMask {
		return in, nil
	}
	s, sErr := url.Parse(strings.TrimSpace(stored))
	if sErr != nil || s.User == nil {
		return "", fmt.Errorf("测绘代理带着凭据掩码，但没有已存的代理凭据可保留：请填完整地址")
	}
	kept, ok := storedUserinfo(strings.TrimSpace(stored))
	if !ok {
		// The stored userinfo parses (s.User != nil above), so the raw span
		// exists; this branch only guards a future change to that invariant.
		kept = s.User.String()
	}
	return replaceUserinfo(in, kept), nil
}

// storedUserinfo returns the userinfo segment exactly as written in the
// stored URL — re-encoding it through url.Userinfo.String() would rewrite
// characters the operator typed verbatim.
func storedUserinfo(stored string) (string, bool) {
	start, end, ok := userinfoSpan(stored)
	if !ok {
		return "", false
	}
	return stored[start:end], true
}

// replaceUserinfo rewrites the userinfo of raw to replacement, keeping every
// other byte. A URL whose authority carries no `@` is returned unchanged.
func replaceUserinfo(raw, replacement string) string {
	start, end, ok := userinfoSpan(raw)
	if !ok {
		return raw
	}
	return raw[:start] + replacement + raw[end:]
}

// userinfoSpan locates the userinfo segment of raw: after `scheme://`, the
// authority runs to the first `/`, `?` or `#`; a `@` in it splits userinfo
// from host. Returns the span's [start, end) or ok=false when absent.
func userinfoSpan(raw string) (int, int, bool) {
	i := strings.Index(raw, "://")
	if i < 0 {
		return 0, 0, false
	}
	authorityEnd := len(raw)
	for j := i + 3; j < len(raw); j++ {
		if raw[j] == '/' || raw[j] == '?' || raw[j] == '#' {
			authorityEnd = j
			break
		}
	}
	authority := raw[i+3 : authorityEnd]
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return 0, 0, false
	}
	return i + 3, i + 3 + at, true
}
