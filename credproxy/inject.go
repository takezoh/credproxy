package credproxy

import "github.com/takezoh/credproxy/core/delivery"

// action describes what the route handler should do with a resolved Injection.
type action = delivery.Action

const (
	actForward    = delivery.ActionForward
	actReturnBody = delivery.ActionReturnBody
	actNoUpstream = delivery.ActionNoUpstream
)

// requestPlan holds the mutations to apply to an outbound request.
type requestPlan = delivery.Plan

func decideAction(cfg Route, injection *Injection) action {
	return delivery.DecideAction(cfg.Upstream, injection.BodyReplace)
}

func planRequest(cfg Route, injection *Injection) requestPlan {
	return delivery.BuildPlan(cfg.StripInboundAuth, injection)
}

func mergeCSV(existing, add string) string { return delivery.MergeCSV(existing, add) }

func needsRefresh(refreshOn []int, status int) bool { return delivery.NeedsRefresh(refreshOn, status) }
