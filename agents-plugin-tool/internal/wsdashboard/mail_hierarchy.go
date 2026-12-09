package wsdashboard

import "strings"

// MailHierarchy projects dashboard identity from memory alone. Never call the
// rail's cold reader here: sending or reading mail must not probe files or Git.
func (d *Daemon) MailHierarchy(viewerRoot, replyID, label string) string {
	if d.index == nil {
		return label
	}
	sender, ok := d.index.Session(replyID)
	if !ok {
		return label
	}
	reg := sender.Registration
	if label == "" {
		label = sender.Label
	}
	branch := d.mailBranch(replyID, reg)
	viewer := Registration{Project: viewerRoot}
	for _, session := range d.index.Sessions() {
		if normalizeMailboxDir(session.Registration.Project) == normalizeMailboxDir(viewerRoot) {
			viewer = session.Registration
			if viewer.GitCommonDir != "" {
				break
			}
		}
	}
	return mailHierarchy(viewer, reg, branch, label)
}

// mailBranch resolves a session's branch from loaded evidence only: the rail's
// worktree entry (a detached HEAD has no branch), then the last known snapshot,
// then the registration's captured branch.
func (d *Daemon) mailBranch(replyID string, reg Registration) string {
	branch, _ := d.mailGitState(replyID, reg)
	return branch
}

func (d *Daemon) mailGitState(replyID string, reg Registration) (string, bool) {
	branch, detached := reg.Branch, reg.Detached
	branchKnown := false
	if d.rail != nil {
		d.rail.mu.Lock()
		for _, repo := range d.rail.repos {
			for _, entry := range repo.Entries {
				if normalizeMailboxDir(entry.Path) == normalizeMailboxDir(reg.Project) {
					branchKnown = true
					branch, detached = entry.Branch, entry.Detached
					if entry.Detached {
						branch = ""
					}
				}
			}
		}
		d.rail.mu.Unlock()
	}
	if !branchKnown && d.snapshots != nil {
		if snap := d.snapshots.lastKnown(d.dir, replyID); snap != nil && snap.Repo != nil {
			branch, detached = snap.Repo.Branch, snap.Repo.Detached
			if snap.Repo.Detached {
				branch = ""
			}
		}
	}
	if detached {
		branch = ""
	}
	return branch, detached
}

func mailRepoRoot(reg Registration) string {
	common := strings.TrimRight(strings.ReplaceAll(reg.GitCommonDir, `\`, "/"), "/")
	if i := strings.Index(common+"/", "/.git/"); i >= 0 {
		return common[:i]
	}
	return ""
}

func mailHierarchy(viewer, sender Registration, branch, label string) string {
	parts := []string{}
	root := mailRepoRoot(sender)
	sameDir := sender.Project != "" && normalizeMailboxDir(viewer.Project) == normalizeMailboxDir(sender.Project)
	sameRepo := root != "" && normalizeMailboxDir(root) == normalizeMailboxDir(mailRepoRoot(viewer))
	switch {
	case sameDir:
		parts = append(parts, "$(SameWorktree)")
	case root == "":
		parts = append(parts, lastElem(sender.Project))
	default:
		prefix := lastElem(root)
		if sameRepo {
			prefix = "$(SameRepo)"
		}
		parts = append(parts, prefix)
		linked := normalizeMailboxDir(root) != normalizeMailboxDir(sender.Project)
		if linked || sameRepo {
			location := "(" + lastElem(sender.Project) + ")"
			if branch != "" {
				location = branch + " " + location
			}
			parts = append(parts, location)
		} else if branch != "" {
			parts = append(parts, branch)
		}
	}
	labelRunes := []rune(strings.TrimSpace(label))
	if len(labelRunes) > 32 {
		labelRunes = labelRunes[:32]
	}
	if len(labelRunes) > 0 {
		parts = append(parts, string(labelRunes))
	}
	clean := []string{}
	for _, part := range parts {
		part = strings.Join(strings.Fields(strings.NewReplacer(";", "", "]", "").Replace(part)), " ")
		if part != "" {
			clean = append(clean, part)
		}
	}
	result := []rune(strings.Join(clean, " / "))
	if len(result) > 120 {
		result = result[:120]
	}
	return strings.TrimSpace(string(result))
}
