// Shared GitHub fetch used by the build-time knowledge fetch. The runtime
// source performs the same two calls itself so it can report phases and skip
// an unchanged head; the mapping and validation live in MapArchive, so both
// modes apply one protocol.
package kbsource

import (
	"context"

	"github.com/c1ayooo/4zrcin/internal/githubapi"
)

// Fetch downloads the newest commit of repo@ref and returns its tarball and
// commit SHA. apiBase is normally empty (githubapi.DefaultBase); tests point it
// at a local server.
func Fetch(ctx context.Context, apiBase, repo, ref, token, proxy string) (archive []byte, commit string, err error) {
	client, err := githubapi.New(githubapi.Config{Base: apiBase, Token: token, Proxy: proxy})
	if err != nil {
		return nil, "", err
	}
	commit, err = client.LatestCommit(ctx, repo, ref)
	if err != nil {
		return nil, "", err
	}
	archive, err = client.Tarball(ctx, repo, commit)
	if err != nil {
		return nil, "", err
	}
	return archive, commit, nil
}

// CanonicalMap maps a tarball to canonical knowledge JSON keyed by <id>.json,
// the exact bytes both the runtime source and the build-time fetch write.
func CanonicalMap(archive []byte) (map[string][]byte, error) {
	targets, err := MapArchive(archive)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(targets))
	for _, tgt := range targets {
		out[tgt.Path] = tgt.Data
	}
	return out, nil
}
