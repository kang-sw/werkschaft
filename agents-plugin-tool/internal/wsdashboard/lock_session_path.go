package wsdashboard

import (
	"strings"
	"sync"
)

// lockSessionPathDepth bounds the parent walk, guarding against corrupt
// cycles and pathological chains.
const lockSessionPathDepth = 16

// lockUnknownExternalOwner is the owner the lock projector assigns to holders
// that no hosted session claims.
const lockUnknownExternalOwner = "unknown external"

// lockSessionPath is the Session Rail identity of a lock owner:
// <root_dir> / <branch> / <lead_label> / <subagents...>. Every field is
// optional so the lock timeline can omit empty segments; subagents run from
// the lead's direct child down to the owner and exclude the lead itself.
type lockSessionPath struct {
	Detached  bool     `json:"detached,omitempty"`
	Worktree  string   `json:"worktree,omitempty"`
	RootDir   string   `json:"root_dir,omitempty"`
	Branch    string   `json:"branch,omitempty"`
	LeadLabel string   `json:"lead_label,omitempty"`
	Subagents []string `json:"subagents,omitempty"`
}

// lockAgentRecord answers from the agent runner's RAM, which serves open and
// closed subagents alike.
func (d *Daemon) lockAgentRecord(replyID string) (AgentRecordSnapshot, bool) {
	if host, ok := d.agents.(AgentMetadataHost); ok {
		return host.AgentRecord(replyID)
	}
	return AgentRecordSnapshot{}, false
}

// lockIndexSession reads the session row as indexed, without Index.Session's
// liveness and lifecycle derivation, which calls into the runner.
func (d *Daemon) lockIndexSession(replyID string) (Session, bool) {
	if d.index == nil {
		return Session{}, false
	}
	d.index.mu.Lock()
	defer d.index.mu.Unlock()
	entry := d.index.sessions[replyID]
	if entry == nil {
		return Session{}, false
	}
	return entry.session, true
}

// lockSessionHierarchy projects owner's rail identity from memory alone, like
// MailHierarchy: no file, Git, or lifecycle probe may run on the /api/locks
// path. It returns nil when nothing about the owner is known.
func (d *Daemon) lockSessionHierarchy(owner string) *lockSessionPath {
	if owner == "" || owner == lockUnknownExternalOwner {
		return nil
	}
	var (
		leafToRoot []string
		visited    = map[string]bool{}
		cur        = owner
		rec        AgentRecordSnapshot
		recOK      bool
		sess       Session
		sessOK     bool
		gitReg     Registration
		gitID      string
	)
	for hops := 1; ; hops++ {
		visited[cur] = true
		rec, recOK = d.lockAgentRecord(cur)
		sess, sessOK = d.lockIndexSession(cur)
		// Keep the nearest loaded executing worktree independently of ancestry labels.
		if gitReg.Project == "" {
			if sessOK && sess.Project != "" {
				gitReg, gitID = sess.Registration, cur
			} else if recOK && rec.Root != "" {
				gitReg, gitID = Registration{Project: rec.Root}, cur
			}
		}
		parent := ""
		if recOK && rec.Parent != nil {
			parent = rec.Parent.ReplyID
		}
		if parent == "" && sessOK {
			parent = sess.ParentReplyID
		}
		if parent == "" || visited[parent] || hops >= lockSessionPathDepth {
			break
		}
		label := rec.Label
		if label == "" {
			label = sess.Label
		}
		if label = strings.TrimSpace(label); label != "" {
			leafToRoot = append(leafToRoot, label)
		}
		cur = parent
	}
	out := &lockSessionPath{}
	for i := len(leafToRoot) - 1; i >= 0; i-- {
		out.Subagents = append(out.Subagents, leafToRoot[i])
	}
	if gitReg.Project != "" {
		if root := d.lockRepoRoot(gitReg); root != "" {
			out.RootDir = lastElem(root)
		} else {
			out.RootDir = lastElem(gitReg.Project)
		}
		out.Branch, out.Detached = d.mailGitState(gitID, gitReg)
		if out.Detached {
			out.Worktree = lastElem(gitReg.Project)
		}
	}
	if sessOK {
		out.LeadLabel = sess.Label
	}
	if out.RootDir == "" && recOK {
		out.RootDir = lastElem(rec.Root)
	}
	if out.LeadLabel == "" && recOK {
		out.LeadLabel = rec.Label
	}
	out.RootDir = strings.TrimSpace(out.RootDir)
	out.Branch = strings.TrimSpace(out.Branch)
	out.LeadLabel = strings.TrimSpace(out.LeadLabel)
	if out.RootDir == "" && out.Branch == "" && out.LeadLabel == "" && len(out.Subagents) == 0 {
		return nil
	}
	return out
}

// lockRepoRoot uses only evidence already loaded by the rail and its cold readers.
func (d *Daemon) lockRepoRoot(reg Registration) string {
	if root := mailRepoRoot(reg); root != "" {
		return root
	}
	if d.rail != nil {
		d.rail.mu.Lock()
		defer d.rail.mu.Unlock()
		for root, repo := range d.rail.repos {
			if !repo.Read {
				continue
			}
			for _, entry := range repo.Entries {
				if normalizeMailboxDir(entry.Path) == normalizeMailboxDir(reg.Project) {
					return root
				}
			}
		}
	}
	for _, cache := range []*sync.Map{&worktreeMains, &railFallbacks} {
		var root string
		cache.Range(func(key, value any) bool {
			if normalizeMailboxDir(key.(string)) == normalizeMailboxDir(reg.Project) && value.(string) != "" {
				root = value.(string)
				return false
			}
			return true
		})
		if root != "" {
			return root
		}
	}
	project := strings.ReplaceAll(reg.Project, `\`, "/")
	if i := strings.Index(strings.ToLower(project), "/.ws-worktrees/"); i >= 0 {
		rest := project[i+len("/.ws-worktrees/"):]
		if repo, _, ok := strings.Cut(rest, "/"); ok && repo != "" {
			return repo
		}
	}
	return ""
}
