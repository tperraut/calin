package auth

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"slices"

	"calin/internal/proto"
	"calin/internal/secret"
)

type browserRecord struct {
	ID         string            `json:"id"`
	Hash       string            `json:"hash"`
	PairedAt   uint64            `json:"paired_at"`
	PairedWith *proto.PairedWith `json:"paired_with,omitzero"`
	UserAgent  *string           `json:"user_agent,omitzero"`
	LastSeen   *uint64           `json:"last_seen,omitzero"`
}

type browserFile struct {
	Browsers []browserRecord `json:"browsers"`
}

type BrowsersLoaded struct {
	File     LoadedFile
	Browsers int
}

func (r *browserRecord) UnmarshalJSON(data []byte) error {
	type record browserRecord
	if err := parseObject(data, (*record)(r), "id", "hash", "paired_at"); err != nil {
		return err
	}
	h, err := decode64(r.Hash)
	if r.ID == "" || err != nil || len(h) != 32 ||
		r.PairedWith != nil && *r.PairedWith != proto.PairedWithFirst &&
			*r.PairedWith != proto.PairedWithCode {
		return ErrLocked
	}
	return nil
}

func OpenPairedBrowsers(path string, c Clock) (*PairedBrowsers, BrowsersLoaded) {
	p := NewPairedBrowsers(c)
	p.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, BrowsersLoaded{File: Missing}
	}
	var f browserFile
	if err == nil {
		err = parseObject(data, &f, "browsers")
	}
	ids := map[string]bool{}
	for _, b := range f.Browsers {
		if ids[b.ID] {
			err = ErrLocked
		}
		ids[b.ID] = true
	}
	if err != nil {
		p.locked = true
		return p, BrowsersLoaded{File: Corrupt}
	}
	p.browsers = f.Browsers
	return p, BrowsersLoaded{Loaded, len(f.Browsers)}
}

func (p *PairedBrowsers) save(records []browserRecord) error {
	if p.path == "" {
		return nil
	}
	data, err := json.Marshal(browserFile{records}, jsontext.WithIndent("  "))
	if err != nil || secret.WriteAtomically(p.path, data) != nil {
		return ErrNotSaved
	}
	return nil
}

func (p *PairedBrowsers) Flush() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.flush()
}
func (p *PairedBrowsers) flush() error {
	if !p.unsaved || p.locked {
		return nil
	}
	if err := p.save(p.browsers); err != nil {
		return err
	}
	p.unsaved = false
	return nil
}

type PairedBrowserInfo struct {
	ID         string
	PairedAt   uint64
	PairedWith *proto.PairedWith
	UserAgent  *string
	LastSeen   *uint64
	Current    bool
}

func clone[T any](v *T) *T {
	if v == nil {
		return nil
	}
	return new(*v)
}

func (p *PairedBrowsers) List(current *Holder) []PairedBrowserInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]PairedBrowserInfo, 0, len(p.browsers))
	for _, r := range p.browsers {
		out = append(
			out,
			PairedBrowserInfo{
				r.ID,
				r.PairedAt,
				clone(r.PairedWith),
				clone(r.UserAgent),
				clone(r.LastSeen),
				current != nil && current.Equal(browserHolder(r.ID)),
			},
		)
	}
	if i := slices.IndexFunc(out, func(v PairedBrowserInfo) bool { return v.Current }); i > 0 {
		v := out[i]
		copy(out[1:], out[:i])
		out[0] = v
	}
	return out
}
