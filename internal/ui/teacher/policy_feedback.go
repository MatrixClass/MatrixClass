package teacher

import (
	"fmt"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

// publishPolicy pushes the classroom rule to the online students and layers
// the per-student "禁止上网" flags (noInternetIDs) on top: those students get
// the rule with BlockInternet=true instead of the base rule, so the class rule
// (app whitelist, site rules) keeps applying to everyone else.
func (a *App) publishPolicy(rule core.PolicyRule) {
	results := make(map[string]string)
	var online []string
	for _, student := range a.listStudents() {
		if student.Status != core.StatusOffline {
			results[student.ID] = "等待回执"
			online = append(online, student.ID)
		}
	}
	a.policyMu.Lock()
	a.policySequence++
	request := fmt.Sprintf("policy-%d", a.policySequence)
	a.policyRequest, a.policySnapshot, a.policyResults = request, rule, results
	var blocked, others []string
	for _, id := range online {
		if a.noInternetIDs[id] {
			blocked = append(blocked, id)
		} else {
			others = append(others, id)
		}
	}
	a.policyMu.Unlock()

	base := rule
	base.BlockInternet = false
	blockedRule := rule
	blockedRule.BlockInternet = true
	switch {
	case len(blocked) == 0:
		a.sendControlEnvelopeWithRequest(protocol.MsgPolicySync, base, nil, request)
	case len(others) == 0:
		a.sendControlEnvelopeWithRequest(protocol.MsgPolicySync, blockedRule, nil, request)
	default:
		a.sendControlEnvelopeWithRequest(protocol.MsgPolicySync, base, others, request)
		a.sendControlEnvelopeWithRequest(protocol.MsgPolicySync, blockedRule, blocked, request)
	}
}

func (a *App) PolicyForRegistration(id string) (string, core.PolicyRule) {
	a.policyMu.Lock()
	defer a.policyMu.Unlock()
	if a.policyRequest != "" {
		a.policyResults[id] = "等待回执"
	}
	rule := a.policySnapshot
	rule.LockScreen = false
	rule.BlockInternet = a.noInternetIDs[id]
	return a.policyRequest, rule
}

// InternetBlockedFor reports whether the student is in the per-student
// "禁止上网" set.
func (a *App) InternetBlockedFor(id string) bool {
	a.policyMu.Lock()
	defer a.policyMu.Unlock()
	return a.noInternetIDs[id]
}

func (a *App) RecordPolicyResult(id, request string, result core.PolicyResult) {
	a.policyMu.Lock()
	defer a.policyMu.Unlock()
	if _, ok := a.policyResults[id]; !ok || request == "" || request != a.policyRequest {
		return
	}
	switch result.Status {
	case "ok":
		a.policyResults[id] = "已执行"
		if a.policySnapshot.Mode == "off" {
			a.policyResults[id] = "已撤销"
		}
	case "blocked":
		a.policyResults[id] = "已禁止上网"
	case "blocked_proxy":
		// Non-Windows students only have the local filter proxy, so their
		// label must not claim the machine itself is offline.
		a.policyResults[id] = "已禁网（仅代理）"
	case "proxy":
		a.policyResults[id] = "代理已加载"
	case "proxy_unavailable":
		a.policyResults[id] = "网站代理不可用"
	case "failed":
		a.policyResults[id] = "执行失败"
	}
}

func (a *App) policyResultLabel(id string) string {
	a.policyMu.Lock()
	defer a.policyMu.Unlock()
	return a.policyResults[id]
}

func (a *App) policySummary() string {
	a.policyMu.Lock()
	defer a.policyMu.Unlock()
	if a.policyRequest == "" {
		return "未下发"
	}
	var waiting, failed int
	for _, label := range a.policyResults {
		switch label {
		case "等待回执":
			waiting++
		case "执行失败", "网站代理不可用":
			failed++
		}
	}
	return fmt.Sprintf("回执 %d/%d · 异常 %d", len(a.policyResults)-waiting, len(a.policyResults), failed)
}
