package livetv

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"
)

// IdentityConflictKind names one kind of lineup or guide identity problem.
type IdentityConflictKind string

// Identity conflict kinds.
const (
	// ConflictDuplicateEntry: playlist entries identical in guide id, name and
	// title were collapsed into the one source in Keys. Count is the number of
	// entries collapsed, the kept one included.
	ConflictDuplicateEntry IdentityConflictKind = "duplicate-entry"
	// ConflictSharedIdentity: entries share a guide id, name or title but
	// differ in title or name. Each keeps its own key, listed in Keys; Count is
	// the number of distinct sources.
	ConflictSharedIdentity IdentityConflictKind = "shared-identity"
	// ConflictAmbiguousGuideName: a guide display name could not be matched
	// one to one, so the sources in Keys get no guide by name. Count is the
	// number of guide channels involved.
	ConflictAmbiguousGuideName IdentityConflictKind = "ambiguous-guide-name"
)

// Conflict report bounds. A hostile playlist or guide can produce one
// conflict per entry or channel; the report keeps the first ones in a
// deterministic order and counts the rest.
const (
	maxIdentityConflicts   = 64
	maxIdentityConflictKey = 8
)

// IdentityConflict is one identity problem found while building the lineup or
// matching the guide. It carries source keys and a count only: never an
// address, header value, credential, title or guide text. Core has no way to
// show these yet (CORE-4867); the report is kept for that host contract.
type IdentityConflict struct {
	Kind  IdentityConflictKind
	Keys  []string
	Count int
}

// identityConflicts is a bounded conflict list in a deterministic order.
// Callers add every conflict they find (their number is already bounded by
// the lineup or the relevant guide channels), then finish it once.
type identityConflicts struct {
	items   []IdentityConflict
	dropped int
}

func (c *identityConflicts) add(kind IdentityConflictKind, keys []string, count int) {
	keys = slices.Clone(keys)
	slices.Sort(keys)
	keys = slices.Compact(keys)
	if len(keys) > maxIdentityConflictKey {
		// Copy, so the report does not pin the full key list.
		keys = slices.Clone(keys[:maxIdentityConflictKey])
	}
	c.items = append(c.items, IdentityConflict{Kind: kind, Keys: keys, Count: count})
}

// finish orders the conflicts by kind then keys, so the report does not
// depend on playlist or guide order, and keeps the first maxIdentityConflicts.
func (c *identityConflicts) finish() {
	slices.SortStableFunc(c.items, func(a, b IdentityConflict) int {
		if n := strings.Compare(string(a.Kind), string(b.Kind)); n != 0 {
			return n
		}
		return slices.Compare(a.Keys, b.Keys)
	})
	if len(c.items) > maxIdentityConflicts {
		c.dropped = len(c.items) - maxIdentityConflicts
		// Copy, so the cached lineup does not pin the dropped items.
		c.items = slices.Clone(c.items[:maxIdentityConflicts])
	}
}

func (c *identityConflicts) list() []IdentityConflict {
	out := make([]IdentityConflict, len(c.items))
	for i, item := range c.items {
		out[i] = IdentityConflict{Kind: item.Kind, Keys: slices.Clone(item.Keys), Count: item.Count}
	}
	return out
}

// IdentityConflicts reports the identity conflicts of the last lineup refresh
// and of the last successful guide read for that lineup, at most maxIdentityConflicts of
// each, and how many more were found and not listed.
func (p *Provider) IdentityConflicts() (conflicts []IdentityConflict, unlisted int) {
	l, _ := p.cached()
	if l == nil {
		return nil, 0
	}
	conflicts = l.conflicts.list()
	unlisted = l.conflicts.dropped
	l.guideMu.Lock()
	conflicts = append(conflicts, l.guideConflicts.list()...)
	unlisted += l.guideConflicts.dropped
	l.guideMu.Unlock()
	return conflicts, unlisted
}

// variantKey derives the key of an entry that shares its identity with other
// entries, from the raw identity, the raw guide id and the case-folded title
// and name. The raw identity keeps entries of different identities apart,
// even ones that differ only in case, and the guide id keeps apart identities
// spelled alike but taken from different fields. It
// deliberately leaves out the stream address, which can carry a credential in
// its path, and the group, which providers reshuffle. The "cv-" prefix keeps
// variant keys apart from plain ones: a hostile identity spelled like another
// entry's hash input still cannot take its key.
func variantKey(identity, guideID, title, name string) string {
	h := sha256.New()
	for _, part := range [...]string{identity, guideID, foldName(title), foldName(name)} {
		// Length-prefix each part so no choice of text makes two different
		// tuples hash the same input.
		h.Write(binary.AppendUvarint(nil, uint64(len(part))))
		h.Write([]byte(part))
	}
	return "cv-" + hex.EncodeToString(h.Sum(nil)[:10])
}

func foldName(name string) string {
	return strings.Map(foldRune, strings.TrimSpace(name))
}
