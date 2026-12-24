package mcp

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdoc"
)

type implementInput struct {
	Target implementTargetInput `json:"target"`
	Facts  implementFactsInput  `json:"facts,omitempty"`
	Policy implementPolicyInput `json:"policy,omitempty"`
	Format string               `json:"format,omitempty"`
	// ReviewPhase is the review_phase config value ("off" | "lite" | "full")
	// resolved under the caller's session key by the route.resolve_implement
	// handler. It is config, not a caller argument, so it never parses from the
	// call; an unset or unknown value normalizes to the builtin "lite".
	ReviewPhase string `json:"-"`
}

type implementTargetInput struct {
	Kind       string `json:"kind,omitempty"`
	Label      string `json:"label,omitempty"`
	TicketStem string `json:"ticket_stem,omitempty"`
	TicketPath string `json:"ticket_path,omitempty"`
	ScopeLabel string `json:"scope_label,omitempty"`
	ScopeSlug  string `json:"scope_slug,omitempty"`
}

type implementFactsInput = wsdoc.Facts
type implementScopeFactsInput = wsdoc.ScopeFacts
type implementComplexityFactsInput = wsdoc.ComplexityFacts
type implementRiskFactsInput = wsdoc.RiskFacts

type implementPolicyInput struct {
	Branch implementBranchPolicyInput `json:"branch,omitempty"`
	Review implementReviewPolicyInput `json:"review,omitempty"`
	Docs   implementDocsPolicyInput   `json:"docs,omitempty"`
}

// IdentityVouch is lead judgment, bound to both the observed branch and ticket.
// It is not inferred from target.ticket_stem or from commit contents.
type implementIdentityVouch struct {
	Branch     string `json:"branch"`
	TicketStem string `json:"ticket_stem"`
}

type implementBranchPolicyInput struct {
	IdentityVouch *implementIdentityVouch `json:"identity_vouch,omitempty"`
	MergeTarget   factString              `json:"merge_target,omitempty"`
	AllowRename   factString              `json:"allow_rename,omitempty"`
	MergeConfirm  factString              `json:"merge_confirm,omitempty"`
}

type implementReviewPolicyInput struct {
	Override factString `json:"override,omitempty"`
}

type implementDocsPolicyInput struct {
	Mode   factString `json:"mode,omitempty"`
	Reason factString `json:"reason,omitempty"`
}

type implementResult struct {
	Verdict         implementVerdict      `json:"verdict"`
	NextInstruction string                `json:"next_instruction"`
	Target          implementResultTarget `json:"target"`
	Scope           string                `json:"scope"`
	RouteFacts      string                `json:"route_facts"`
	Reason          string                `json:"reason"`
	Conditions      []string              `json:"conditions"`
	Warnings        []string              `json:"warnings"`
	Agenda          implementAgenda       `json:"agenda"`
	TodoReplaced    bool                  `json:"todo_replaced"`
	Raw             string                `json:"raw"`
}

type implementResultTarget struct {
	Kind       string `json:"kind,omitempty"`
	Label      string `json:"label,omitempty"`
	TicketStem string `json:"ticket_stem,omitempty"`
	TicketPath string `json:"ticket_path,omitempty"`
	ScopeLabel string `json:"scope_label,omitempty"`
	ScopeSlug  string `json:"scope_slug,omitempty"`
}

type implementVerdict struct {
	ReviewPhase    string              `json:"-"`
	ReviewOverride string              `json:"-"`
	Delegation     string              `json:"delegation"`
	BranchPlan     implementBranchPlan `json:"branch_plan"`
	ReviewAlloc    string              `json:"review_alloc"`
	NeedReview     bool                `json:"need_review"`
	DocMode        string              `json:"doc_mode"`
}

type implementBranchPlan struct {
	Action             string   `json:"action"`
	CurrentBranch      string   `json:"current_branch"`
	TargetBranch       string   `json:"target_branch,omitempty"`
	MergeTarget        string   `json:"merge_target,omitempty"`
	MergeConfirm       string   `json:"merge_confirm,omitempty"`
	StartCommit        string   `json:"start_commit,omitempty"`
	Reason             string   `json:"reason"`
	Warnings           []string `json:"warnings"`
	SuspectedOwnerStem string   `json:"suspected_owner_stem,omitempty"`
}

type implementAgenda struct {
	Delegation  string                `json:"delegation"`
	BranchPlan  implementBranchPlan   `json:"branch_plan"`
	ReviewAlloc string                `json:"review_alloc"`
	NeedReview  bool                  `json:"need_review"`
	DocMode     string                `json:"doc_mode"`
	DocReason   string                `json:"doc_reason,omitempty"`
	NeedDoc     bool                  `json:"need_doc"`
	Target      implementResultTarget `json:"target"`
	Scope       string                `json:"scope"`
	RouteFacts  string                `json:"route_facts"`
	Conditions  []string              `json:"conditions"`
	Warnings    []string              `json:"warnings"`
}

type implementBranchObservation struct {
	CurrentBranch        string
	StartCommit          string
	Upstream             string
	Ahead                int
	Behind               int
	TargetExists         bool
	MergeRootRefConflict string
	AheadOfMergeRoot     int
	BehindMergeRoot      int
	// TargetAheadOfMergeRoot counts commits the observed target impl branch
	// carries ahead of its own merge root, measured only when TargetExists.
	// AheadOfMergeRoot measures the CURRENT branch, which on the create path is
	// the merge root itself (always 0 ahead) and so says nothing about a
	// leftover target branch; this field is what the create path reads to tell
	// a fully-landed cleanup remnant (0) from un-landed unique work (>0).
	TargetAheadOfMergeRoot int
	TargetBehindMergeRoot  int
}

type normalizedImplementFacts struct {
	Span                   string
	Surface                string
	NewPublicSymbol        string
	NewTypeContract        string
	TestSurface            string
	ReusePoints            string
	SideEffectRisk         string
	CorrectnessRisk        string
	FitRisk                string
	TestRisk               string
	SecurityOrContractRisk string
	ReviewOverride         string
	ReviewPhase            string
	DocModePolicy          string
	DocReason              string
	MergeTargetPolicy      string
	AllowRename            string
	MergeConfirmPolicy     string
	ScopeSlug              string
	TicketStem             string
	IdentityVouch          *implementIdentityVouch
}

func parseImplementInput(args map[string]any) (implementInput, error) {
	format, err := parseRouteFormat(args["format"])
	if err != nil {
		return implementInput{}, err
	}
	targetMap, ok := args["target"].(map[string]any)
	if !ok {
		if _, exists := args["target"]; !exists {
			return implementInput{}, fmt.Errorf("target is required")
		}
		return implementInput{}, fmt.Errorf("target must be an object")
	}
	target, err := parseImplementTarget(targetMap)
	if err != nil {
		return implementInput{}, err
	}
	// Route facts are the ticket's, not the caller's: they are populated and
	// design-reviewed once at authoring and read here from the ticket body. A
	// caller that still sends them is not defaulted or merged — that would
	// leave two sources for one judgment — it is told where they now live.
	if _, sent := args["facts"]; sent {
		return implementInput{}, fmt.Errorf("facts are not a caller argument: route facts are read from the ticket's %q section", wsdoc.RouteFactsHeading)
	}
	policy, err := parseImplementPolicy(args["policy"])
	if err != nil {
		return implementInput{}, err
	}
	return implementInput{Target: target, Policy: policy, Format: format}, nil
}

func parseImplementTarget(m map[string]any) (implementTargetInput, error) {
	kindFact, err := parseObjectString(m, "kind")
	if err != nil {
		return implementTargetInput{}, fmt.Errorf("target.%w", err)
	}
	kind := normalizeToken(kindFact.Value)
	switch kind {
	case "", "unknown":
		kind = "unknown"
	case "ticket", "inline":
	default:
		return implementTargetInput{}, fmt.Errorf("invalid target.kind %q: want one of ticket, inline, unknown", kind)
	}
	label, err := parseObjectString(m, "label")
	if err != nil {
		return implementTargetInput{}, fmt.Errorf("target.%w", err)
	}
	stem, err := parseObjectString(m, "ticket_stem")
	if err != nil {
		return implementTargetInput{}, fmt.Errorf("target.%w", err)
	}
	path, err := parseObjectString(m, "ticket_path")
	if err != nil {
		return implementTargetInput{}, fmt.Errorf("target.%w", err)
	}
	scopeLabel, err := parseObjectString(m, "scope_label")
	if err != nil {
		return implementTargetInput{}, fmt.Errorf("target.%w", err)
	}
	scopeSlug, err := parseObjectString(m, "scope_slug")
	if err != nil {
		return implementTargetInput{}, fmt.Errorf("target.%w", err)
	}
	out := implementTargetInput{
		Kind:       kind,
		Label:      strings.TrimSpace(label.Value),
		TicketStem: strings.TrimSpace(stem.Value),
		TicketPath: strings.TrimSpace(path.Value),
		ScopeLabel: strings.TrimSpace(scopeLabel.Value),
		ScopeSlug:  strings.TrimSpace(scopeSlug.Value),
	}
	if out.Label == "" {
		out.Label = firstNonEmpty(out.TicketPath, out.TicketStem, out.Kind)
	}
	return out, nil
}

// implementRouteFactsSource is the resolved provenance of a run's route facts.
// Status is the named outcome the verdict reports: a missing or unreadable
// block is stated, never silently replaced by a conservative default verdict,
// because a capable caller obeys a conservative default without noticing that
// the facts it was derived from do not exist.
type implementRouteFactsSource struct {
	Facts  implementFactsInput
	Status string // "ticket" | "absent" | "unreadable" | "ad-hoc"
	Detail string
	// Ticket names the target ticket (its path, else its stem) for the stop
	// instruction's remedy.
	Ticket string
}

// routeFactGroups maps each accepted `## Route Facts` row key to the fact group
// it belongs to. A key outside this set makes the block unreadable rather than
// being ignored: a populator that drifts from the resolver must be visible at
// the first run, not silently downgrade the whole ticket to unknown facts.
var routeFactGroups = map[string]string{
	"scope.span":                  "scope",
	"scope.surface":               "scope",
	"scope.new_public_symbol":     "scope",
	"scope.new_type_contract":     "scope",
	"scope.test_surface":          "scope",
	"complexity.reuse_points":     "complexity",
	"complexity.side_effect_risk": "complexity",
	"risk.correctness":            "risk",
	"risk.fit":                    "risk",
	"risk.test":                   "risk",
	"risk.security_or_contract":   "risk",
}

// loadImplementRouteFacts resolves the run's facts from the target. A ticket
// target reads them through the wsdoc ticket projection; an ad-hoc target has
// no ticket to read, and its description in the caller's task block is the
// contract instead. Every failure resolves to a named status with unknown
// facts rather than an error, so a fact problem is reported in the verdict the
// caller reads rather than swallowing the branch plan the caller also needs.
func loadImplementRouteFacts(root string, target implementTargetInput, env []string) implementRouteFactsSource {
	source := readImplementRouteFacts(root, target, env)
	if target.Kind == "ticket" {
		source.Ticket = firstNonEmpty(strings.TrimSpace(target.TicketPath), strings.TrimSpace(target.TicketStem))
	}
	return source
}

func readImplementRouteFacts(root string, target implementTargetInput, env []string) implementRouteFactsSource {
	if target.Kind != "ticket" {
		return implementRouteFactsSource{Status: "ad-hoc"}
	}
	info, label, err := implementTicketInfo(root, target, env)
	if label == "" {
		return implementRouteFactsSource{Status: "absent", Detail: "ticket target carries no ticket_path or ticket_stem to read facts from"}
	}
	if err != nil {
		// A ticket file that is not there is the same condition as a ticket
		// with no facts in it — nothing was populated — and reads better as
		// such than as a malformed block. Any other read failure is genuinely
		// unreadable. Neither detail repeats the absolute path the error
		// carries: the caller was handed the board-relative one.
		if errors.Is(err, fs.ErrNotExist) {
			return implementRouteFactsSource{Status: "absent", Detail: fmt.Sprintf("%s does not exist", label)}
		}
		return implementRouteFactsSource{Status: "unreadable", Detail: fmt.Sprintf("cannot read %s", label)}
	}
	if !info.RouteFactsPresent {
		return implementRouteFactsSource{Status: "absent", Detail: fmt.Sprintf("%s has no %s section", label, wsdoc.RouteFactsHeading)}
	}
	if len(info.RouteFacts) == 0 {
		return implementRouteFactsSource{Status: "unreadable", Detail: fmt.Sprintf("%s in %s has no fact rows", wsdoc.RouteFactsHeading, label)}
	}
	grouped := map[string]any{}
	// Sorted so a table with several unrecognized rows always names the same
	// one: a verdict that reports a different key per run is not reproducible
	// evidence for the caller acting on it.
	keys := make([]string, 0, len(info.RouteFacts))
	for key := range info.RouteFacts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := info.RouteFacts[key]
		group, ok := routeFactGroups[key]
		if !ok {
			return implementRouteFactsSource{Status: "unreadable", Detail: fmt.Sprintf("unrecognized route fact %q in %s", key, label)}
		}
		bucket, ok := grouped[group].(map[string]any)
		if !ok {
			bucket = map[string]any{}
			grouped[group] = bucket
		}
		bucket[strings.TrimPrefix(key, group+".")] = value
	}
	facts, err := parseImplementFacts(grouped)
	if err != nil {
		return implementRouteFactsSource{Status: "unreadable", Detail: fmt.Sprintf("%s in %s: %v", wsdoc.RouteFactsHeading, label, err)}
	}
	// A value the table did not supply is checked last, so a row that is
	// present but wrong is named as wrong rather than as absent. Completeness
	// is checked at all because an omitted row, or one with an empty value
	// cell, otherwise parses to the same `unknown` an author can write
	// deliberately — and an all-unknown risk set allocates the *smallest*
	// review, so the silent direction of that drift is toward less scrutiny.
	if missing := missingRouteFactKeys(info.RouteFacts); len(missing) > 0 {
		return implementRouteFactsSource{Status: "unreadable", Detail: fmt.Sprintf("%s in %s is missing %s", wsdoc.RouteFactsHeading, label, strings.Join(missing, ", "))}
	}
	return implementRouteFactsSource{Facts: facts, Status: "ticket"}
}

// implementTicketInfo reads the target's ticket projection and the label the
// verdict names it by. A path is authoritative when the caller gives one;
// otherwise the stem is resolved against the board, since the tool accepts a
// target carrying only a stem and such a target is no less routable.
func implementTicketInfo(root string, target implementTargetInput, env []string) (wsdoc.TicketInfo, string, error) {
	if path := strings.TrimSpace(target.TicketPath); path != "" {
		info, err := wsdoc.TicketAt(root, path)
		return info, path, err
	}
	stem := strings.TrimSpace(target.TicketStem)
	if stem == "" {
		return wsdoc.TicketInfo{}, "", fs.ErrNotExist
	}
	info, err := wsdoc.TicketsStatus(root, wsdoc.TicketStatusOptions{TicketStem: stem, Resolve: true, Env: env})
	if err != nil {
		return wsdoc.TicketInfo{}, stem, fs.ErrNotExist
	}
	return *info, info.Path, nil
}

// missingRouteFactKeys names the accepted facts the table did not supply,
// sorted so the same table always reports the same list.
func missingRouteFactKeys(facts map[string]string) []string {
	missing := []string{}
	for key := range routeFactGroups {
		if strings.TrimSpace(facts[key]) == "" {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	return missing
}

// routeFactsMissing reports whether the run has no facts to route from. An
// ad-hoc target is not missing facts; it has none by design.
func routeFactsMissing(status string) bool {
	return status == "absent" || status == "unreadable"
}

func implementRouteFactsLine(source implementRouteFactsSource) string {
	switch source.Status {
	case "ticket":
		return "read from the ticket"
	case "ad-hoc":
		return "n/a (ad-hoc target; the description in your task block is the contract)"
	default:
		return fmt.Sprintf("missing (%s) - %s", source.Status, source.Detail)
	}
}

func parseImplementFacts(raw any) (implementFactsInput, error) {
	return wsdoc.ParseImplementFacts(raw)
}

func parseImplementPolicy(raw any) (implementPolicyInput, error) {
	if raw == nil {
		return implementPolicyInput{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return implementPolicyInput{}, fmt.Errorf("policy must be an object")
	}
	var out implementPolicyInput
	var err error
	if group, ok := m["branch"]; ok && group != nil {
		gm, ok := group.(map[string]any)
		if !ok {
			return out, fmt.Errorf("policy.branch must be an object")
		}
		if rawVouch, present := gm["identity_vouch"]; present {
			vouch, ok := rawVouch.(map[string]any)
			if !ok {
				return out, fmt.Errorf("policy.branch.identity_vouch must be an object with branch and ticket_stem")
			}
			branch, branchOK := vouch["branch"].(string)
			stem, stemOK := vouch["ticket_stem"].(string)
			if !branchOK || !stemOK || strings.TrimSpace(branch) == "" || strings.TrimSpace(stem) == "" {
				return out, fmt.Errorf("policy.branch.identity_vouch requires nonempty branch and ticket_stem strings")
			}
			out.Branch.IdentityVouch = &implementIdentityVouch{Branch: strings.TrimSpace(branch), TicketStem: strings.TrimSpace(stem)}
		}
		if out.Branch.MergeTarget, err = parseObjectString(gm, "merge_target"); err != nil {
			return out, fmt.Errorf("policy.branch.%w", err)
		}
		if out.Branch.AllowRename, err = parseEnumFact(gm, "allow_rename", []string{"yes", "no", "unknown"}); err != nil {
			return out, fmt.Errorf("policy.branch.%w", err)
		}
		if out.Branch.MergeConfirm, err = parseEnumFact(gm, "merge_confirm", []string{"skip", "ask", "unknown"}); err != nil {
			return out, fmt.Errorf("policy.branch.%w", err)
		}
	}
	if group, ok := m["review"]; ok && group != nil {
		gm, ok := group.(map[string]any)
		if !ok {
			return out, fmt.Errorf("policy.review must be an object")
		}
		var err error
		// "lead-only" is gone from this enum with the allocation it named: the
		// caller executes the change, so an allocation that made the caller its
		// own reviewer can no longer resolve. A caller that still sends it gets
		// the enum error rather than a silent promotion to independent review.
		if out.Review.Override, err = parseEnumFact(gm, "override", []string{"auto", "single", "partitioned"}); err != nil {
			return out, fmt.Errorf("policy.review.%w", err)
		}
	}
	if group, ok := m["docs"]; ok && group != nil {
		gm, ok := group.(map[string]any)
		if !ok {
			return out, fmt.Errorf("policy.docs must be an object")
		}
		var err error
		if out.Docs.Mode, err = parseEnumFact(gm, "mode", []string{"standard", "skip-with-reason", "unknown"}); err != nil {
			return out, fmt.Errorf("policy.docs.%w", err)
		}
		if out.Docs.Reason, err = parseObjectString(gm, "reason"); err != nil {
			return out, fmt.Errorf("policy.docs.%w", err)
		}
	}
	return out, nil
}
