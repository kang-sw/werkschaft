package wsagent

import (
	"math"
	"strings"
	"time"
)

const (
	AgentSpawnBatchTool        = "agent.spawn_batch"
	AgentCollectionReleaseTool = "agent.collection_release"
	MaxCollectionTimeoutSec    = math.MaxInt64 / int64(time.Second)
)

// AgentBatchItem carries one validated item across the token route. Error
// keeps parse failures in input order without admitting them to the runner.
type AgentBatchItem struct {
	Spawn    *AgentSpawnRequest         `json:"spawn,omitempty"`
	Playbook *AgentPlaybookSpawnRequest `json:"playbook,omitempty"`
	Error    string                     `json:"error,omitempty"`
}

type AgentBatchRequest struct {
	Agents     []AgentBatchItem `json:"agents"`
	Collect    bool             `json:"collect,omitempty"`
	Mode       CollectionMode   `json:"mode,omitempty"`
	TimeoutSec int              `json:"timeout_sec,omitempty"`
}

type AgentBatchItemResult struct {
	OK       bool     `json:"ok"`
	ID       string   `json:"id,omitempty"`
	Address  string   `json:"address,omitempty"`
	Status   string   `json:"status,omitempty"`
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

type AgentBatchResult struct {
	Results    []AgentBatchItemResult `json:"results"`
	Collection *AgentCollection       `json:"collection,omitempty"`
}

func (req *AgentBatchRequest) validate() error {
	if len(req.Agents) == 0 {
		return badRequest("%s: agents must be a non-empty array", AgentSpawnBatchTool)
	}
	if req.TimeoutSec < 0 || int64(req.TimeoutSec) > MaxCollectionTimeoutSec {
		return badRequest("%s: timeout_sec is out of range", AgentSpawnBatchTool)
	}
	if req.Collect {
		switch req.Mode {
		case "":
			req.Mode = CollectionTurnDone
		case CollectionTurnDone, CollectionAnyMail:
		default:
			return badRequest("%s: mode must be turn_done or any_mail", AgentSpawnBatchTool)
		}
	}
	return nil
}

// AgentSpawnBatch performs ordinary child admission for each item and seals
// successful memberships after the last admission returns.
func (r *Runner) AgentSpawnBatch(caller AgentCaller, req AgentBatchRequest, render AgentPlaybookRenderer) (AgentBatchResult, error) {
	if err := req.validate(); err != nil {
		return AgentBatchResult{}, err
	}
	if err := checkExploreBatch(caller); err != nil {
		return AgentBatchResult{}, err
	}
	var group *spawnCollection
	if req.Collect {
		group = r.newSpawnCollection(caller.Parent, req.Mode, req.TimeoutSec)
	}
	out := AgentBatchResult{Results: make([]AgentBatchItemResult, 0, len(req.Agents))}
	for _, item := range req.Agents {
		out.Results = append(out.Results, r.launchBatchItem(caller, item, render, group))
	}
	if group != nil {
		out.Collection = group.seal()
	}
	return out, nil
}

func (r *Runner) launchBatchItem(caller AgentCaller, item AgentBatchItem, render AgentPlaybookRenderer, group *spawnCollection) AgentBatchItemResult {
	if item.Error != "" {
		return AgentBatchItemResult{Error: item.Error}
	}
	var member *collectionMember
	if group != nil {
		member = &collectionMember{group: group}
	}
	var res AgentSpawnResult
	var err error
	switch {
	case item.Playbook != nil && item.Spawn == nil:
		playbook := *item.Playbook
		playbook.Owned = nil // Batch members always use ordinary report ownership.
		res, err = r.agentSpawnPlaybook(caller, playbook, render, member)
	case item.Spawn != nil && item.Playbook == nil:
		res, err = r.agentSpawn(caller, *item.Spawn, nil, member)
	default:
		err = badRequest("%s: item must describe one child", AgentSpawnBatchTool)
	}
	if err != nil {
		return AgentBatchItemResult{Error: err.Error()}
	}
	return AgentBatchItemResult{OK: true, ID: strings.TrimPrefix(res.Address, "id:"), Address: res.Address, Status: res.Status, Warnings: res.Warnings}
}
