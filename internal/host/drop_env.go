package host

import "strings"

// dropEnvNames removes the variables named in names from an environment, by
// exact name and case-insensitively like every other lookup here. It is the
// exact-name counterpart of Config.DropEnvPrefixes: a model variable inherited
// from zrcin's own environment must not reach the harness, and a prefix would
// take the neighbouring CYBER_* settings with it.
func dropEnvNames(env, names []string) []string {
	if len(names) == 0 {
		return env
	}
	dropped := make(map[string]struct{}, len(names))
	for _, name := range names {
		dropped[strings.ToUpper(name)] = struct{}{}
	}
	kept := env[:0]
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok {
			if _, hit := dropped[strings.ToUpper(k)]; hit {
				continue
			}
		}
		kept = append(kept, kv)
	}
	return kept
}
