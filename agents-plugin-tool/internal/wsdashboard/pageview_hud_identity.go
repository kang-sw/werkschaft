package wsdashboard

import "strings"

// projectHUDIdentity enriches display chips from the resident record host.
// A missing host/record retains the live row's metadata without a disk fallback.
func projectHUDIdentity(nodes []HUDNode, host AgentMetadataHost) {
	for i := range nodes {
		n := &nodes[i]
		n.Playbook, _, _ = strings.Cut(n.Playbook, ":")
		if host != nil && !n.Native && n.ReplyID != "" {
			if rec, ok := host.AgentRecord(n.ReplyID); ok {
				if rec.Playbook != "" {
					n.Playbook, _, _ = strings.Cut(rec.Playbook, ":")
				}
				switch {
				case rec.Role != "":
					n.Role = rec.Role
				case rec.Lead:
					n.Role = "lead"
				default:
					// AgentMetadataHost records are daemon-hosted sessions.
					n.Role = "worker"
				}
				if rec.Authority != "" {
					n.Authority = rec.Authority
				}
			}
		}
		projectHUDIdentity(n.Children, host)
	}
}
