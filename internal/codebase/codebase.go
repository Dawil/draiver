// Package codebase is the codebase entity (drv-069): a local repo path — the same
// string an attempt records as `repo` — plus a draiver-stored, human-addressable ID.
//
// Identity is the path. The ID is stored rather than derived on every read, so a
// later ticket can move a codebase's path without changing its ID. IDs carry the
// reserved `cb-` prefix, which no ticket id may start with (see ValidateTicketID),
// so `<codebase-id>@<n>` can never be confused with `<ticket>@<attempt>`.
//
// The registry is one JSON file at the data root (store.Root.CodebasesPath). It is
// not a directory because store.ListTickets treats every subdirectory of the data
// root as a ticket. Per-repo *settings* stay in config.Repos.
//
// This is unrelated to the `type: codebase` belief-ledger ticket (drv-037), which
// drv-075 retired (see docs/codebases.md).
package codebase

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dawil/draiver/internal/attempt"
	"github.com/Dawil/draiver/internal/store"
)

// Prefix is the reserved codebase-ID prefix. Every codebase ID starts with it and
// no ticket id may (ValidateTicketID).
const Prefix = "cb-"

// Rule is the ID rule in words, quoted by every refusal so the message names it.
const Rule = "codebase IDs must match cb-<slug> (lowercase letters, digits and single hyphens, e.g. cb-draiver), and the cb- prefix is reserved for codebases: no ticket id may start with it"

// slugMax caps the derived slug so IDs stay short.
const slugMax = 40

var idRE = regexp.MustCompile(`^cb-[a-z0-9]+(-[a-z0-9]+)*$`)

// Codebase is one registered codebase.
type Codebase struct {
	ID         string    `json:"id"`
	Path       string    `json:"path"`
	Registered time.Time `json:"registered"`
}

// registryFile is the on-disk shape of codebases.json.
type registryFile struct {
	Codebases []Codebase `json:"codebases"`
}

// Registry is the loaded set of codebases, sorted by ID.
type Registry struct {
	Codebases []Codebase
}

// ValidateTicketID refuses a ticket id that would be ambiguous with a codebase ID.
func ValidateTicketID(id string) error {
	if strings.HasPrefix(strings.ToLower(id), Prefix) {
		return fmt.Errorf("ticket id %q is refused: %s", id, Rule)
	}
	return nil
}

// ValidateID checks a codebase ID against the grammar, and refuses one that equals
// an existing ticket dir (a ticket created before the prefix was reserved).
func ValidateID(root store.Root, id string) error {
	if !idRE.MatchString(id) {
		return fmt.Errorf("codebase ID %q is refused: %s", id, Rule)
	}
	if root.Exists(id) {
		return fmt.Errorf("codebase ID %q is refused: a ticket with that id already exists under %s; %s", id, root.Dir, Rule)
	}
	return nil
}

// NormalizePath is the comparison form of a repo path: trimmed and cleaned, so
// `/a/b/` and `/a/b` are one codebase. An empty path stays empty.
func NormalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

// Slug derives the ID stem from a path's last element.
func Slug(path string) string {
	raw := strings.ToLower(filepath.Base(NormalizePath(path)))
	var b strings.Builder
	dash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > slugMax {
		s = strings.Trim(s[:slugMax], "-")
	}
	if s == "" {
		s = "repo"
	}
	return s
}

// Load reads the registry. A missing file is an empty registry.
func Load(root store.Root) (Registry, error) {
	data, err := os.ReadFile(root.CodebasesPath())
	if errors.Is(err, fs.ErrNotExist) {
		return Registry{}, nil
	}
	if err != nil {
		return Registry{}, fmt.Errorf("read codebases: %w", err)
	}
	var f registryFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Registry{}, fmt.Errorf("parse %s: %w", root.CodebasesPath(), err)
	}
	reg := Registry{Codebases: f.Codebases}
	reg.sort()
	return reg, nil
}

func (r *Registry) sort() {
	sort.Slice(r.Codebases, func(i, j int) bool { return r.Codebases[i].ID < r.Codebases[j].ID })
}

func save(root store.Root, r Registry) error {
	r.sort()
	data, err := json.MarshalIndent(registryFile{Codebases: r.Codebases}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := root.CodebasesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".codebases-*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// ByID returns the codebase with that ID.
func (r Registry) ByID(id string) (Codebase, bool) {
	for _, c := range r.Codebases {
		if c.ID == id {
			return c, true
		}
	}
	return Codebase{}, false
}

// ByPath returns the codebase registered for that path (normalized).
func (r Registry) ByPath(path string) (Codebase, bool) {
	p := NormalizePath(path)
	for _, c := range r.Codebases {
		if NormalizePath(c.Path) == p {
			return c, true
		}
	}
	return Codebase{}, false
}

// Find resolves an ID or a path. A relative path argument is also tried absolute.
func (r Registry) Find(arg string) (Codebase, bool) {
	if c, ok := r.ByID(arg); ok {
		return c, true
	}
	if c, ok := r.ByPath(arg); ok {
		return c, true
	}
	if abs, err := filepath.Abs(arg); err == nil {
		return r.ByPath(abs)
	}
	return Codebase{}, false
}

// nextID picks the first free `cb-<slug>`, `cb-<slug>-2`, … for path: not taken
// in the registry and not an existing ticket dir.
func (r Registry) nextID(root store.Root, path string) string {
	base := Prefix + Slug(path)
	for n := 1; ; n++ {
		id := base
		if n > 1 {
			id = base + "-" + strconv.Itoa(n)
		}
		if _, taken := r.ByID(id); taken {
			continue
		}
		if root.Exists(id) {
			continue
		}
		return id
	}
}

// RecordedPaths returns every distinct (normalized) repo path recorded by an
// attempt under the root, with its attempt count.
func RecordedPaths(root store.Root) (map[string]int, error) {
	counts := map[string]int{}
	tickets, err := root.ListTickets()
	if err != nil {
		return nil, err
	}
	for _, t := range tickets {
		atts, err := root.ListAttempts(t)
		if err != nil {
			return nil, err
		}
		for _, a := range atts {
			m, err := attempt.LoadMeta(root, t, a)
			if err != nil {
				continue // an unreadable attempt.md names no repo; it is not this command's to fail on
			}
			if p := NormalizePath(m.Repo); p != "" {
				counts[p]++
			}
		}
	}
	return counts, nil
}

// Sync registers every path in paths that has no codebase yet, in sorted order so
// the IDs it assigns are deterministic. Existing codebases keep their IDs. It
// returns the resulting registry and the codebases it added.
func Sync(root store.Root, paths []string) (Registry, []Codebase, error) {
	var reg Registry
	var added []Codebase
	err := withLock(root, func() error {
		var err error
		if reg, err = Load(root); err != nil {
			return err
		}
		norm := make([]string, 0, len(paths))
		seen := map[string]bool{}
		for _, p := range paths {
			if p = NormalizePath(p); p != "" && !seen[p] {
				seen[p] = true
				norm = append(norm, p)
			}
		}
		sort.Strings(norm)
		now := time.Now().UTC().Truncate(time.Second)
		for _, p := range norm {
			if _, ok := reg.ByPath(p); ok {
				continue
			}
			c := Codebase{ID: reg.nextID(root, p), Path: p, Registered: now}
			reg.Codebases = append(reg.Codebases, c)
			added = append(added, c)
		}
		if len(added) == 0 {
			return nil
		}
		return save(root, reg)
	})
	reg.sort()
	return reg, added, err
}

// Add registers path under an explicit id (or a derived one when id is empty). It
// refuses an invalid or colliding id, and a path that is already registered.
func Add(root store.Root, path, id string) (Codebase, error) {
	p := NormalizePath(path)
	if p == "" {
		return Codebase{}, fmt.Errorf("a codebase path is required")
	}
	var out Codebase
	err := withLock(root, func() error {
		reg, err := Load(root)
		if err != nil {
			return err
		}
		if c, ok := reg.ByPath(p); ok {
			return fmt.Errorf("path %s is already registered as %s", p, c.ID)
		}
		if id == "" {
			id = reg.nextID(root, p)
		}
		if err := ValidateID(root, id); err != nil {
			return err
		}
		if c, ok := reg.ByID(id); ok {
			return fmt.Errorf("codebase ID %q is refused: already used by %s", id, c.Path)
		}
		out = Codebase{ID: id, Path: p, Registered: time.Now().UTC().Truncate(time.Second)}
		reg.Codebases = append(reg.Codebases, out)
		return save(root, reg)
	})
	return out, err
}

// Rename changes a codebase's ID; its path is unchanged.
func Rename(root store.Root, from, to string) (Codebase, error) {
	var out Codebase
	err := withLock(root, func() error {
		reg, err := Load(root)
		if err != nil {
			return err
		}
		c, ok := reg.Find(from)
		if !ok {
			return fmt.Errorf("codebase %q not found", from)
		}
		if c.ID == to {
			out = c
			return nil
		}
		// Investigations (drv-071) are stored under <data>/<codebase-id>/ and
		// addressed by the ID, so renaming would orphan them.
		if root.Exists(c.ID) {
			return fmt.Errorf("codebase %s can't be renamed: it has investigations under %s, addressed %s@<n>", c.ID, root.TicketDir(c.ID), c.ID)
		}
		if err := ValidateID(root, to); err != nil {
			return err
		}
		if other, ok := reg.ByID(to); ok {
			return fmt.Errorf("codebase ID %q is refused: already used by %s", to, other.Path)
		}
		for i := range reg.Codebases {
			if reg.Codebases[i].ID == c.ID {
				reg.Codebases[i].ID = to
				out = reg.Codebases[i]
			}
		}
		return save(root, reg)
	})
	return out, err
}
