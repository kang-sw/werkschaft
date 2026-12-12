package wsclaudeimport

import (
	"bytes"
	"container/list"
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type ListerOptions struct {
	MaxEntries    int
	MaxBytes      int64
	IdleTTL       time.Duration
	Now           func() time.Time
	SearchScanCap int
}
type ListRequest struct {
	Workspace      string
	SourceDirs     []string
	VerifyCwd      bool
	Query          string
	Page, PageSize int
}
type Lister struct {
	cache   *headCache
	scanCap int
}

func NewLister(o ListerOptions) *Lister {
	if o.MaxEntries <= 0 {
		o.MaxEntries = HeadCacheMaxEntries
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = HeadCacheMaxBytes
	}
	if o.IdleTTL <= 0 {
		o.IdleTTL = 10 * time.Minute
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.SearchScanCap <= 0 {
		o.SearchScanCap = 500
	}
	return &Lister{&headCache{order: list.New(), entries: map[headKey]*list.Element{}, maxEntries: o.MaxEntries, maxBytes: o.MaxBytes, ttl: o.IdleTTL, now: o.Now}, o.SearchScanCap}
}
func (l *Lister) CacheStats() CacheStats { return l.cache.Stats() }

type candidate struct {
	path, name string
	info       os.FileInfo
}

func completeLines(b []byte) [][]byte {
	i := bytes.LastIndexByte(b, '\n')
	if i < 0 {
		return nil
	}
	return bytes.Split(b[:i], []byte{'\n'})
}
func readHead(path string) head {
	f, err := fsys.Open(path)
	if err != nil {
		return head{}
	}
	defer f.Close()
	b := make([]byte, HeadReadBytes)
	n, _ := io.ReadFull(f, b)
	h := head{}
	for _, line := range completeLines(b[:n]) {
		r, ok := parseRecord(line)
		if !ok {
			continue
		}
		if h.id == "" {
			h.id = r.SessionID
		}
		if h.cwd == "" {
			h.cwd = r.Cwd
		}
		if h.prompt == "" && r.Type == "user" && !r.IsLocalCommand {
			h.prompt = truncateRunes(r.Text, 300)
		}
	}
	return h
}
func (l *Lister) List(ctx context.Context, req ListRequest) (ListResult, error) {
	page, size := req.Page, req.PageSize
	if page < 1 {
		page = 1
	}
	if size == 0 {
		size = DefaultPageSize
	}
	if size < 1 {
		size = 1
	}
	if size > MaxPageSize {
		size = MaxPageSize
	}
	out := ListResult{Workspace: req.Workspace, SourceDirs: req.SourceDirs, Page: page, PageSize: size, Items: []ListItem{}}
	var cs []candidate
	for _, dir := range req.SourceDirs {
		canonicalDir, err := fsys.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		dir = canonicalDir
		entries, err := fsys.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 || e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".jsonl") || strings.HasPrefix(e.Name(), "agent-") {
				continue
			}
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			cs = append(cs, candidate{filepath.Join(dir, e.Name()), e.Name(), info})
		}
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].info.ModTime().Equal(cs[j].info.ModTime()) {
			if cs[i].name == cs[j].name {
				return cs[i].path < cs[j].path
			}
			return cs[i].name < cs[j].name
		}
		return cs[i].info.ModTime().After(cs[j].info.ModTime())
	})
	load := func(c candidate) ListItem {
		k := headKey{c.path, c.info.Size(), c.info.ModTime().UnixNano()}
		h, ok := l.cache.get(k)
		if !ok {
			h = readHead(c.path)
			l.cache.put(k, h)
		}
		if h.id == "" {
			h.id = strings.TrimSuffix(c.name, filepath.Ext(c.name))
		}
		return ListItem{SessionID: h.id, FilePath: c.path, FirstPrompt: h.prompt, Cwd: h.cwd, UpdatedAt: c.info.ModTime().UTC().Format(time.RFC3339), SizeBytes: c.info.Size(), LargeTranscript: c.info.Size() > LargeTranscriptBytes}
	}
	start := func(total int) int {
		if page-1 > total/size {
			return total
		}
		n := (page - 1) * size
		if n > total {
			return total
		}
		return n
	}
	if req.Query == "" && !req.VerifyCwd {
		out.Total = len(cs)
		s := start(len(cs))
		end := s + size
		if end > len(cs) {
			end = len(cs)
		}
		for _, c := range cs[s:end] {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			out.Items = append(out.Items, load(c))
		}
		return out, nil
	}
	canonical, _ := fsys.EvalSymlinks(req.Workspace)
	q := strings.ToLower(req.Query)
	var matches []ListItem
	for i, c := range cs {
		if i >= l.scanCap {
			out.SearchTruncated = true
			break
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		item := load(c)
		if req.VerifyCwd && item.Cwd != "" && pathKey(item.Cwd) != pathKey(req.Workspace) && (canonical == "" || pathKey(item.Cwd) != pathKey(canonical)) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(item.FirstPrompt+"\n"+item.SessionID+"\n"+item.Cwd), q) {
			continue
		}
		matches = append(matches, item)
	}
	out.Total = len(matches)
	s := start(len(matches))
	end := s + size
	if end > len(matches) {
		end = len(matches)
	}
	out.Items = append(out.Items, matches[s:end]...)
	return out, nil
}
