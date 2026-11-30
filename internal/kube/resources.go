package kube

import (
	"context"
	"encoding/json"
	"fmt"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/kevin-shelaga/kates/internal/substrate"
)

// computeKeys are where each value of a substrate.Compute lives under
// spec.template.resources, in substrate.ComputeLabel's order.
var computeKeys = [4][2]string{{"requests", "cpu"}, {"limits", "cpu"}, {"requests", "memory"}, {"limits", "memory"}}

// SetPoolResources implements substrate.PoolSource. The new values are
// parsed as Kubernetes quantities before any call. The pool is read, and
// refused unless its values are still old; then one JSON merge patch sets
// each changed value, or removes it with null, under spec.template.resources,
// leaving every other key there and in the template alone, and carries the
// resourceVersion the pool was read at, so a change in between is rejected.
func (s *poolSource) SetPoolResources(ctx context.Context, namespace, name string, old, new substrate.Compute) error {
	if err := substrate.CheckCompute(old, new); err != nil {
		return err
	}
	if err := checkQuantities(new); err != nil {
		return err
	}
	key := namespace + "/" + name
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	res := s.pools.Namespace(namespace)
	obj, err := res.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return classifyPools("reading", key, err)
	}
	if computeOf(obj.Object) != old {
		return &substrate.Error{Kind: substrate.ErrAborted, Msg: "pool " + key + " changed since the last refresh"}
	}
	resources := map[string]any{}
	for i, k := range computeKeys {
		if new.Field(i) == old.Field(i) {
			continue
		}
		side, _ := resources[k[0]].(map[string]any)
		if side == nil {
			side = map[string]any{}
			resources[k[0]] = side
		}
		var v any // null removes the value
		if n := new.Field(i); n != "" {
			v = n
		}
		side[k[1]] = v
	}
	body, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": obj.GetResourceVersion()},
		"spec":     map[string]any{"template": map[string]any{"resources": resources}},
	})
	if err != nil {
		return &substrate.Error{Kind: substrate.ErrOther, Msg: err.Error()}
	}
	if _, err := res.Patch(ctx, name, types.MergePatchType, body, metav1.PatchOptions{}); err != nil {
		return classifyPools("patching", key, err)
	}
	return nil
}

// checkQuantities parses each value of c with the Kubernetes parser and
// refuses one it rejects, one not above 0 and a request above its limit.
func checkQuantities(c substrate.Compute) error {
	var q [4]*resource.Quantity
	for i := range computeKeys {
		v := c.Field(i)
		if v == "" {
			continue
		}
		p, err := resource.ParseQuantity(v)
		if err != nil {
			return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("%s %q: %v", substrate.ComputeLabel(i), v, err)}
		}
		if p.Sign() <= 0 {
			return &substrate.Error{Kind: substrate.ErrOther, Msg: substrate.ComputeLabel(i) + " must be more than 0"}
		}
		q[i] = &p
	}
	for i := 0; i < len(q); i += 2 {
		if q[i] != nil && q[i+1] != nil && q[i].Cmp(*q[i+1]) > 0 {
			return &substrate.Error{Kind: substrate.ErrOther, Msg: fmt.Sprintf("%s %s is more than its limit %s", substrate.ComputeLabel(i), c.Field(i), c.Field(i+1))}
		}
	}
	return nil
}
