package delivery_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/takezoh/credproxy/core/delivery"
	"github.com/takezoh/credproxy/core/model"
)

func TestDecideAction(t *testing.T) {
	cases := []struct {
		name     string
		upstream string
		body     []byte
		want     delivery.Action
	}{
		{"body replace", "https://example.com", []byte(`{"ok":true}`), delivery.ActionReturnBody},
		{"forward", "https://example.com", nil, delivery.ActionForward},
		{"no upstream", "", nil, delivery.ActionNoUpstream},
		{"body wins", "https://example.com", []byte("x"), delivery.ActionReturnBody},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := delivery.DecideAction(tc.upstream, tc.body); got != tc.want {
				t.Errorf("DecideAction = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildPlan(t *testing.T) {
	plan := delivery.BuildPlan(false, &model.Injection{
		Headers:       map[string]string{"Authorization": "Bearer tok", "X-Extra": "v"},
		AppendHeaders: map[string]string{"anthropic-beta": "oauth-2025-04-20"},
		Query:         map[string]string{"api_key": "abc"},
	})
	if plan.SetHeaders["Authorization"] != "Bearer tok" || plan.SetHeaders["X-Extra"] != "v" {
		t.Errorf("SetHeaders = %v", plan.SetHeaders)
	}
	if plan.MergeHeaders["anthropic-beta"] != "oauth-2025-04-20" {
		t.Errorf("MergeHeaders = %v", plan.MergeHeaders)
	}
	if plan.Query["api_key"] != "abc" {
		t.Errorf("Query = %v", plan.Query)
	}
	if len(plan.DeleteHeaders) != 0 {
		t.Errorf("DeleteHeaders = %v, want none", plan.DeleteHeaders)
	}
}

func TestBuildPlanStripInboundAuth(t *testing.T) {
	plan := delivery.BuildPlan(true, &model.Injection{
		Headers: map[string]string{"Authorization": "Bearer new"},
	})
	if !reflect.DeepEqual(plan.DeleteHeaders, []string{"Authorization"}) {
		t.Errorf("DeleteHeaders = %v", plan.DeleteHeaders)
	}
	if plan.SetHeaders["Authorization"] != "Bearer new" {
		t.Errorf("SetHeaders = %v", plan.SetHeaders)
	}
}

func TestBuildPlanEmptyAndNil(t *testing.T) {
	for _, injection := range []*model.Injection{{}, nil} {
		plan := delivery.BuildPlan(false, injection)
		if len(plan.SetHeaders) != 0 || len(plan.MergeHeaders) != 0 || len(plan.Query) != 0 {
			t.Errorf("plan for %v = %+v", injection, plan)
		}
	}
}

func TestMergeCSV(t *testing.T) {
	cases := []struct{ existing, add, want string }{
		{"", "oauth-2025-04-20", "oauth-2025-04-20"},
		{"fine-grained-tool-streaming-2025-05-14", "oauth-2025-04-20",
			"fine-grained-tool-streaming-2025-05-14, oauth-2025-04-20"},
		{"oauth-2025-04-20, context-1m-2025-08-07", "oauth-2025-04-20",
			"oauth-2025-04-20, context-1m-2025-08-07"},
		{"a ,  b", "c", "a, b, c"},
		{"a, b", "", "a, b"},
		{"", "", ""},
		{"a", "b, c", "a, b, c"},
	}
	for _, tc := range cases {
		if got := delivery.MergeCSV(tc.existing, tc.add); got != tc.want {
			t.Errorf("MergeCSV(%q, %q) = %q, want %q", tc.existing, tc.add, got, tc.want)
		}
	}
}

func TestNeedsRefresh(t *testing.T) {
	cases := []struct {
		refreshOn []int
		status    int
		want      bool
	}{
		{[]int{401, 403}, 401, true},
		{[]int{401, 403}, 403, true},
		{[]int{401}, 200, false},
		{nil, 401, false},
		{[]int{}, 401, false},
	}
	for _, tc := range cases {
		if got := delivery.NeedsRefresh(tc.refreshOn, tc.status); got != tc.want {
			t.Errorf("NeedsRefresh(%v, %d) = %v, want %v", tc.refreshOn, tc.status, got, tc.want)
		}
	}
}

func TestHeaderInjection(t *testing.T) {
	headers := delivery.HeaderInjection("Authorization", "Bearer ", "dummy-token")
	if !reflect.DeepEqual(headers, map[string]string{"Authorization": "Bearer dummy-token"}) {
		t.Errorf("HeaderInjection = %v", headers)
	}
}

func TestEnvBody(t *testing.T) {
	body, err := delivery.EnvBody(map[string]string{"B": "dummy-b", "A": "dummy-a"})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded.Env, map[string]string{"A": "dummy-a", "B": "dummy-b"}) {
		t.Errorf("EnvBody = %v", decoded.Env)
	}
}
