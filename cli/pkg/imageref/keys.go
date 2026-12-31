// Package imageref matches workload image references to local CRI images.
package imageref

import (
	"strings"

	"github.com/distribution/reference"
)

// LocalKeys is the set of identities a local image can be matched
// by: its content digest (ID), every repo tag, and every repo digest —
// each normalized through MatchKeys so a workload reference that
// pins by tag OR by digest can match.
func LocalKeys(id string, tags, digests []string) []string {
	var keys []string
	if id := strings.TrimSpace(id); id != "" {
		keys = append(keys, id)
	}
	for _, tag := range tags {
		keys = append(keys, MatchKeys(tag)...)
	}
	for _, digest := range digests {
		keys = append(keys, MatchKeys(digest)...)
	}
	return dedupeStrings(keys)
}

// MatchKeys expands a single image reference into the keys it can
// be matched on: the raw string, the tag-normalized canonical name, and
// — when the reference is digest-pinned — the bare digest (sha256:...)
// so it lines up with a local image's repo digest.
func MatchKeys(image string) []string {
	image = strings.TrimSpace(image)
	if image == "" {
		return nil
	}
	keys := []string{image}
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return keys
	}
	keys = append(keys, reference.TagNameOnly(named).String())
	if digested, ok := named.(reference.Digested); ok {
		keys = append(keys, digested.Digest().String())
	}
	return dedupeStrings(keys)
}

func dedupeStrings(in []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// IsSandbox also protects sandbox images on runtimes that do not mark them pinned.
func IsSandbox(tags []string) bool {
	for _, tag := range tags {
		last := tag[strings.LastIndex(tag, "/")+1:]
		name, _, _ := strings.Cut(last, ":")
		if name == "pause" || name == "pod-infrastructure" {
			return true
		}
	}
	return false
}
