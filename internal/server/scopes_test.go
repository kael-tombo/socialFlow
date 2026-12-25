package server

import (
	"context"
	"testing"

	"github.com/kael-tombo/socialflow-lite/internal/store"
)

func (e *env) scopedKey(scope store.Scope) string {
	e.t.Helper()
	org, err := e.srv.Store.OrgByKey(context.Background(), e.key)
	if err != nil {
		e.t.Fatal(err)
	}
	key, err := e.srv.Store.AddKey(context.Background(), org.ID, scope)
	if err != nil {
		e.t.Fatal(err)
	}
	return key
}

// Every contract route, for every level: allowed keys get past the check, the others get 403.
func TestKeyScopesOverREST(t *testing.T) {
	routes := []struct {
		method, path string
		needs        store.Scope
	}{
		{"GET", "/v1/me", store.ScopeRead},
		{"GET", "/v1/accounts", store.ScopeRead},
		{"GET", "/v1/accounts/acc_none/capabilities", store.ScopeRead},
		{"GET", "/v1/posts/post_none", store.ScopeRead},
		{"GET", "/v1/posts/post_none/analytics", store.ScopeRead},
		{"POST", "/v1/posts", store.ScopePublish},
		{"DELETE", "/v1/posts/post_none", store.ScopePublish},
		{"POST", "/v1/accounts/connect", store.ScopeManage},
		{"DELETE", "/v1/accounts/acc_none", store.ScopeManage},
	}
	e := newEnv(t)
	rank := map[store.Scope]int{store.ScopeRead: 1, store.ScopePublish: 2, store.ScopeManage: 3}
	for scope, have := range rank {
		key := e.scopedKey(scope)
		for _, rt := range routes {
			r := e.call(rt.method, rt.path, key, map[string]string{}, nil)
			if allowed := have >= rank[rt.needs]; allowed == (r.status == 403) {
				t.Errorf("%s key, %s %s: %d %s", scope, rt.method, rt.path, r.status, r.raw)
			}
			if r.status == 403 && errCode(r) != "auth_failed" {
				t.Errorf("a refusal must use a code the contract knows: %s", r.raw)
			}
		}
		if me := e.call("GET", "/v1/me", key, nil, nil); me.body["scope"] != string(scope) {
			t.Errorf("/v1/me must report the key's scope: %s", me.raw)
		}
	}
}

func TestReadKeyChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.connectLinkedIn()
	read := e.scopedKey(store.ScopeRead)
	accounts := e.call("GET", "/v1/accounts", read, nil, nil).body["accounts"].([]any)
	if len(accounts) != 1 {
		t.Fatalf("a read key must see the accounts: %v", accounts)
	}
	id := accounts[0].(map[string]any)["id"].(string)
	body := map[string]string{"channel": "linkedin", "text": "Not allowed"}
	if r := e.call("POST", "/v1/posts", read, body, map[string]string{"Idempotency-Key": "k"}); r.status != 403 {
		t.Fatalf("publish with a read key: %d %s", r.status, r.raw)
	}
	if r := e.call("DELETE", "/v1/accounts/"+id, e.scopedKey(store.ScopePublish), nil, nil); r.status != 403 {
		t.Fatalf("disconnect with a publish key: %d %s", r.status, r.raw)
	}
	if len(e.fake.linkedInPosts) != 0 {
		t.Fatal("a refused post reached LinkedIn")
	}
	// The refusal left no trace: the same idempotency key still works, with a key that may publish.
	if r := e.call("POST", "/v1/posts", e.scopedKey(store.ScopePublish), body, map[string]string{"Idempotency-Key": "k"}); r.status != 201 || r.body["status"] != "published" {
		t.Fatalf("publish key: %d %s", r.status, r.raw)
	}
}

// A key sees exactly the tools it may call, and calling a hidden one by name is still refused.
func TestKeyScopesOverMCP(t *testing.T) {
	e := newEnv(t)
	want := map[store.Scope]int{store.ScopeRead: 4, store.ScopePublish: 7, store.ScopeManage: 9}
	args := map[string]any{"account_id": "acc_none", "post_id": "post_none"}
	for scope, n := range want {
		e.key = e.scopedKey(scope)
		_, list := e.rpc(e.key, 1, "tools/list", nil)
		listed := map[string]bool{}
		for _, x := range list["result"].(map[string]any)["tools"].([]any) {
			listed[x.(map[string]any)["name"].(string)] = true
		}
		if len(listed) != n {
			t.Errorf("%s key lists %d tools, want %d: %v", scope, len(listed), n, listed)
		}
		for _, tool := range mcpTools {
			if status, _, _ := e.tool(tool.Name, args); listed[tool.Name] == (status == 403) {
				t.Errorf("%s key, %s: listed=%v but the call answered %d", scope, tool.Name, listed[tool.Name], status)
			}
		}
	}
}
