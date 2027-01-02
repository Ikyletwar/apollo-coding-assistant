package provider

import (
	"context"
	"testing"
)

type routerProvider struct{ name string }

func (p routerProvider) Name() string   { return p.name }
func (p routerProvider) Vendor() Vendor { return VendorOpenAI }
func (p routerProvider) ChatStream(context.Context, ChatRequest) (<-chan StreamEvent, error) {
	return nil, nil
}

func TestRouterResolvesQualifiedAndUnqualifiedModels(t *testing.T) {
	a, b := routerProvider{"a"}, routerProvider{"b"}
	r := NewRouter(ModelRef{Provider: "a", Model: "one"}, map[string]Provider{"a": a, "b": b})
	p, ref, err := r.Resolve(ModelRef{Model: "two"})
	if err != nil || p.Name() != "a" || ref.Model != "two" {
		t.Fatalf("active resolve: %v %v %v", p, ref, err)
	}
	p, ref, err = r.Resolve(ModelRef{Model: "b/three"})
	if err != nil || p.Name() != "b" || ref.Model != "three" {
		t.Fatalf("qualified resolve: %v %v %v", p, ref, err)
	}
}

func TestRouterSwitchIsAtomicOnMissingProvider(t *testing.T) {
	r := NewRouter(ModelRef{Provider: "a", Model: "one"}, map[string]Provider{"a": routerProvider{"a"}})
	if _, _, err := r.Resolve(ModelRef{Provider: "missing", Model: "two"}); err == nil {
		t.Fatal("missing provider must fail")
	}
	ref := r.Active()
	if ref.Provider != "a" || ref.Model != "one" {
		t.Fatalf("state changed after failed resolve: %+v", ref)
	}
}

func TestRouterSetSwitchesFutureCalls(t *testing.T) {
	a, b := routerProvider{"a"}, routerProvider{"b"}
	r := NewRouter(ModelRef{Provider: "a", Model: "one"}, map[string]Provider{"a": a, "b": b})
	if err := r.Set(ModelRef{Provider: "b", Model: "two"}, b); err != nil {
		t.Fatal(err)
	}
	p, ref, err := r.Resolve(ModelRef{})
	if err != nil || p.Name() != "b" || ref.Model != "two" {
		t.Fatalf("switch: %v %v %v", p, ref, err)
	}
}
