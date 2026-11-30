package substrate

import (
	"fmt"
	"math/big"
	"regexp"
)

// quantityRE is the subset of Kubernetes quantity syntax kates accepts: a
// plain or decimal number with an optional suffix. The Kubernetes client
// parses it authoritatively before anything is sent.
var quantityRE = regexp.MustCompile(`^([0-9]+\.?[0-9]*|\.[0-9]+)(m|k|M|G|T|Ki|Mi|Gi|Ti)?$`)

// quantitySuffix is the multiplier of each suffix quantityRE accepts.
var quantitySuffix = map[string]*big.Rat{
	"":   big.NewRat(1, 1),
	"m":  big.NewRat(1, 1000),
	"k":  big.NewRat(1e3, 1),
	"M":  big.NewRat(1e6, 1),
	"G":  big.NewRat(1e9, 1),
	"T":  big.NewRat(1e12, 1),
	"Ki": big.NewRat(1<<10, 1),
	"Mi": big.NewRat(1<<20, 1),
	"Gi": big.NewRat(1<<30, 1),
	"Ti": big.NewRat(1<<40, 1),
}

// ValidQuantity reports whether s is a quantity kates accepts, e.g. "500m",
// "2", "1.5" or "8Gi".
func ValidQuantity(s string) bool { return quantityRE.MatchString(s) }

// QuantityValue is the value of quantity s: cores for a CPU, bytes for
// memory.
func QuantityValue(s string) (*big.Rat, bool) {
	m := quantityRE.FindStringSubmatch(s)
	if m == nil {
		return nil, false
	}
	n, ok := new(big.Rat).SetString(m[1])
	if !ok {
		return nil, false
	}
	return n.Mul(n, quantitySuffix[m[2]]), true
}

// computeField is one of the four values of a Compute.
type computeField struct {
	label    string // e.g. "CPU request"
	examples string // quantities that fit it
	get      func(*Compute) *string
}

// computeFields are the four values of a Compute, in the order a dialog shows
// them: CPU request and limit, memory request and limit.
var computeFields = []computeField{
	{"CPU request", "500m, 2, 1.5", func(c *Compute) *string { return &c.CPURequest }},
	{"CPU limit", "500m, 2, 1.5", func(c *Compute) *string { return &c.CPULimit }},
	{"memory request", "512Mi, 8Gi", func(c *Compute) *string { return &c.MemRequest }},
	{"memory limit", "512Mi, 8Gi", func(c *Compute) *string { return &c.MemLimit }},
}

// ComputeLabel is the name of field i of a Compute (0 CPU request, 1 CPU
// limit, 2 memory request, 3 memory limit).
func ComputeLabel(i int) string { return computeFields[i].label }

// Field returns value i of c, in ComputeLabel's order.
func (c Compute) Field(i int) string { return *computeFields[i].get(&c) }

// WithField returns c with value i set to v.
func (c Compute) WithField(i int, v string) Compute {
	*computeFields[i].get(&c) = v
	return c
}

// CheckCompute refuses a change of a pool's compute resources from old to
// new that kates does not make: none at all, a changed value that is not a
// quantity kates accepts or is not more than 0, and a request above its
// limit. Values left unchanged are not checked for syntax.
func CheckCompute(old, new Compute) error {
	if old == new {
		return &Error{Kind: ErrOther, Msg: "nothing to change"}
	}
	for i, f := range computeFields {
		v := new.Field(i)
		if v == "" || v == old.Field(i) {
			continue
		}
		q, ok := QuantityValue(v)
		if !ok {
			return &Error{Kind: ErrOther, Msg: fmt.Sprintf("%s %q is not a quantity (e.g. %s)", f.label, v, f.examples)}
		}
		if q.Sign() <= 0 {
			return &Error{Kind: ErrOther, Msg: f.label + " must be more than 0"}
		}
	}
	for i := 0; i < len(computeFields); i += 2 {
		req, lim := new.Field(i), new.Field(i+1)
		if req == "" || lim == "" || (req == old.Field(i) && lim == old.Field(i+1)) {
			continue
		}
		r, ok1 := QuantityValue(req)
		l, ok2 := QuantityValue(lim)
		if ok1 && ok2 && r.Cmp(l) > 0 {
			return &Error{Kind: ErrOther, Msg: fmt.Sprintf("%s %s is more than its limit %s", computeFields[i].label, req, lim)}
		}
	}
	return nil
}
