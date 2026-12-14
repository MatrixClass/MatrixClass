package teacher

import (
	"fmt"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

func (a *App) publishPolicy(rule core.PolicyRule) {
	results := make(map[string]string)
	for _, student := range a.listStudents() {
		if student.Status != core.StatusOffline {
			results[student.ID] = "等待回执"
		}
	}
	a.policyMu.Lock()
	a.policySequence++
	request := fmt.Sprintf("policy-%d", a.policySequence)
	a.policyRequest, a.policySnapshot, a.policyResults = request, rule, results
	a.policyMu.Unlock()
	a.sendControlEnvelopeWithRequest(protocol.MsgPolicySync, rule, nil, request)
}

func (a *App) PolicyForRegistration(id string) (string, core.PolicyRule) {
	a.policyMu.Lock()
	defer a.policyMu.Unlock()
	if a.policyRequest != "" {
		a.policyResults[id] = "等待回执"
	}
	rule := a.policySnapshot
	rule.LockScreen = false
	return a.policyRequest, rule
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
