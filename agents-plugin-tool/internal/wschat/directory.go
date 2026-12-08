package wschat

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsext"
	"strings"
)

func (s *Service) cacheUsers(ctx context.Context, plugin string, users []UserProfile) error {
	records := make([]wsext.CacheUpsertRecord, 0, len(users))
	for _, u := range users {
		d, err := rpcData(u)
		if err != nil {
			return err
		}
		delete(d, "workspace_id")
		delete(d, "ext_user_id")
		records = append(records, record("chat.user", map[string]any{"workspace_id": u.WorkspaceID, "ext_user_id": u.ExtUserID}, d))
	}
	if len(records) == 0 {
		return nil
	}
	return s.upsert(ctx, plugin, records...)
}
func validateIDs(ids []string, max int) error {
	if len(ids) < 1 || len(ids) > max {
		return invalid("invalid number of user IDs")
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return invalid("user ID must be nonempty")
		}
	}
	return nil
}
func (s *Service) UsersGet(ctx context.Context, plugin string, p UsersGetParams) (UsersGetResult, error) {
	if err := validateIDs(p.ExtUserIDs, 100); err != nil {
		return UsersGetResult{}, err
	}
	if _, _, err := s.capabilities(ctx, plugin); err != nil {
		return UsersGetResult{}, err
	}
	var result UsersGetResult
	if err := s.runtime.Call(ctx, plugin, MethodUsersGet, p, &result); err != nil {
		return result, err
	}
	return result, s.cacheUsers(ctx, plugin, result.Users)
}
func (s *Service) UsersSearch(ctx context.Context, plugin string, p UsersSearchParams) (UsersSearchResult, error) {
	c, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return UsersSearchResult{}, err
	}
	if err = c.Require("user_directory"); err != nil {
		return UsersSearchResult{}, err
	}
	p.Limit = clampLimit(p.Limit, 25, 100)
	var result UsersSearchResult
	if err = s.runtime.Call(ctx, plugin, MethodUsersSearch, p, &result); err != nil {
		return result, err
	}
	return result, s.cacheUsers(ctx, plugin, result.Users)
}
func (s *Service) FetchOrgTree(ctx context.Context, plugin string, p OrgTreeParams) (OrgTreeView, error) {
	c, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return OrgTreeView{}, err
	}
	if !c["org_tree"] {
		if err = c.Require("user_directory"); err != nil {
			return OrgTreeView{}, err
		}
		return s.Store.OrgTree(ctx, plugin, p.WorkspaceID, false)
	}
	var result OrgTreeResult
	if err = s.runtime.Call(ctx, plugin, MethodOrgTree, p, &result); err != nil {
		return OrgTreeView{}, err
	}
	records := make([]wsext.CacheUpsertRecord, 0, len(result.Nodes))
	for _, n := range result.Nodes {
		if p.WorkspaceID != "" && n.WorkspaceID != p.WorkspaceID {
			return OrgTreeView{}, invalid("org/tree returned another workspace")
		}
		d, err := rpcData(n)
		if err != nil {
			return OrgTreeView{}, err
		}
		delete(d, "workspace_id")
		delete(d, "org_node_ext_id")
		records = append(records, record("chat.org_node", map[string]any{"workspace_id": n.WorkspaceID, "org_node_ext_id": n.OrgNodeExtID}, d))
	}
	params := wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: records}
	if result.Snapshot && p.RootOrgNodeExtID == "" {
		if p.WorkspaceID == "" {
			return OrgTreeView{}, invalid("org/tree snapshot requires workspace_id")
		}
		params.Mode = wsext.CacheUpsertModeReplaceSnapshot
		params.Scope = map[string]any{"type": "chat.org_node", "workspace_id": p.WorkspaceID}
	}
	applied, err := s.cache.Upsert(ctx, plugin, params)
	if err != nil {
		return OrgTreeView{}, err
	}
	if len(applied.Rejected) > 0 {
		return OrgTreeView{}, invalid(applied.Rejected[0].Message)
	}
	if err = s.cacheUsers(ctx, plugin, result.Users); err != nil {
		return OrgTreeView{}, err
	}
	return s.Store.OrgTree(ctx, plugin, p.WorkspaceID, true)
}
func (s *Service) Members(ctx context.Context, plugin string, p MembersParams) (MembersResult, error) {
	c, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return MembersResult{}, err
	}
	if err = c.Require("member_roster"); err != nil {
		return MembersResult{}, err
	}
	if err = validateTarget(p.ConversationTarget); err != nil {
		return MembersResult{}, err
	}
	p.Limit = clampLimit(p.Limit, 100, 500)
	var result MembersResult
	if err = s.runtime.Call(ctx, plugin, MethodConversationMembers, p, &result); err != nil {
		return result, err
	}
	if result.TotalCount < 0 {
		return result, invalid("negative roster count")
	}
	for _, m := range result.Members {
		if m.ExtUserID == "" || m.JoinedAtMs < 0 || m.Role != "owner" && m.Role != "admin" && m.Role != "member" && m.Role != "guest" {
			return result, invalid("invalid conversation member")
		}
	}
	// Read before caching partial adapter profiles, which may omit a cached name.
	indices := map[string]int{}
	for i, u := range result.Users {
		if u.WorkspaceID == p.WorkspaceID {
			indices[u.ExtUserID] = i
		}
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, m := range result.Members {
		i, ok := indices[m.ExtUserID]
		if (!ok || result.Users[i].DisplayName == "") && !seen[m.ExtUserID] {
			seen[m.ExtUserID] = true
			ids = append(ids, m.ExtUserID)
		}
	}
	// Leave room for plugin/workspace parameters even on SQLite builds with a 999-variable limit.
	const rosterEnrichChunkSize = 500
	for start := 0; start < len(ids); start += rosterEnrichChunkSize {
		chunk := ids[start:min(start+rosterEnrichChunkSize, len(ids))]
		users, err := s.Store.Users(ctx, UserQuery{PluginID: plugin, WorkspaceID: p.WorkspaceID, IDs: chunk})
		if err != nil {
			return result, err
		}
		for _, u := range users {
			if i, ok := indices[u.ExtUserID]; ok {
				if result.Users[i].DisplayName == "" {
					result.Users[i].DisplayName = u.DisplayName
				}
			} else {
				indices[u.ExtUserID] = len(result.Users)
				result.Users = append(result.Users, UserProfile{WorkspaceID: u.WorkspaceExtID, ExtUserID: u.ExtUserID, DisplayName: u.DisplayName, Handle: u.Handle, Email: u.Email, Department: u.Department, Title: u.Title, OrgNodeExtID: u.OrgNodeExtID, AvatarExtRef: u.AvatarExtRef, AvatarBlobID: u.AvatarBlobID, IsBot: u.IsBot, IsSelf: u.IsSelf, RawMetaJSON: u.RawMetaJSON})
			}
		}
	}
	return result, s.cacheUsers(ctx, plugin, result.Users)
}
func (s *Service) OpenDM(ctx context.Context, plugin string, p OpenDMParams) (OpenDMResult, error) {
	c, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return OpenDMResult{}, err
	}
	if err = c.Require("open_dm"); err != nil {
		return OpenDMResult{}, err
	}
	if err = validateIDs(p.ExtUserIDs, 32); err != nil {
		return OpenDMResult{}, err
	}
	if len(p.ExtUserIDs) >= 2 {
		if err = c.Require("mpim"); err != nil {
			return OpenDMResult{}, err
		}
	}
	var result OpenDMResult
	if err = s.runtime.Call(ctx, plugin, MethodConversationOpenDM, p, &result); err != nil {
		return result, err
	}
	cv := result.Conversation
	if cv.Kind != "dm" && cv.Kind != "mpim" {
		return result, invalid("invalid open_dm conversation kind")
	}
	d, err := rpcData(cv)
	if err != nil {
		return result, err
	}
	delete(d, "workspace_id")
	delete(d, "conv_id")
	return result, s.upsert(ctx, plugin, record("chat.conversation", map[string]any{"workspace_id": cv.WorkspaceID, "conv_id": cv.ConvID}, d))
}
func (s *Service) SearchRemote(ctx context.Context, plugin string, p RemoteSearchParams) (RemoteSearchResult, error) {
	c, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return RemoteSearchResult{}, err
	}
	if err = c.Require("search_remote"); err != nil {
		return RemoteSearchResult{}, err
	}
	if strings.TrimSpace(p.Query) == "" || p.Domain != "" && p.Domain != "chat" && p.Domain != "mail" {
		return RemoteSearchResult{}, invalid("invalid search query or domain")
	}
	if p.ConversationExtID != "" && p.WorkspaceID == "" {
		return RemoteSearchResult{}, invalid("workspace_id required with conversation_ext_id")
	}
	p.Limit = clampLimit(p.Limit, 25, 100)
	var result RemoteSearchResult
	err = s.runtime.Call(ctx, plugin, MethodSearchRemote, p, &result)
	return result, err
}
