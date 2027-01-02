package price_expression

import (
	"math"

	"github.com/expr-lang/expr/ast"
)

var dimensions = [...]string{"cr", "cc", "cc1h", "img", "ai", "img_o", "ao"}

// WithInclusiveTotals normalizes OpenAI-style totals. Keep the unadjusted
// values so a different tier can recompute a remainder even after clamping.
func (t TokenParams) WithInclusiveTotals(used map[string]bool) TokenParams {
	mask := 0
	for i, name := range dimensions {
		if used[name] {
			mask |= 1 << i
		}
	}
	raw := t
	if mask != 0 {
		t.inclusive = &raw
	}
	t.P, t.C = raw.remainders(mask)
	return t
}

func (t TokenParams) remainders(mask int) (float64, float64) {
	p, c := t.P, t.C
	for i, count := range [...]float64{t.CR, t.CC, t.CC1h, t.Img, t.AI, t.ImgO, t.AO} {
		if mask&(1<<i) == 0 {
			continue
		}
		if i < 5 {
			p -= count
		} else {
			c -= count
		}
	}
	return math.Max(0, p), math.Max(0, c)
}

// Collect references before patching. A dimension billed outside tier()
// remains shared. A dimension billed only inside another tier must not
// reduce this tier's base, even when two labels are identical.
type tierScopes struct {
	refs   map[*ast.IdentifierNode]int
	bases  map[*ast.IdentifierNode]int
	all    int
	shared int
	tiers  int

	// Only alternatives in the same conditional ladder are exclusive.
	// Independent additive tier() calls must keep their shared exclusions.
	leaves  map[ast.Node]int
	largest int
}

func (s *tierScopes) Visit(node *ast.Node) {
	if id, ok := (*node).(*ast.IdentifierNode); ok {
		for i, name := range dimensions {
			if id.Value == name {
				s.refs[id] = 1 << i
				s.all |= 1 << i
			}
		}
		return
	}
	if cond, ok := (*node).(*ast.ConditionalNode); ok {
		s.leaves[cond] = s.leaves[cond.Exp1] + s.leaves[cond.Exp2]
		s.largest = max(s.largest, s.leaves[cond])
		return
	}
	call, ok := (*node).(*ast.CallNode)
	if !ok || len(call.Arguments) != 2 {
		return
	}
	fn, ok := call.Callee.(*ast.IdentifierNode)
	if !ok || fn.Value != "tier" {
		return
	}
	s.tiers++
	s.leaves[call] = 1
	mask := 0
	var bases []*ast.IdentifierNode
	ast.Find(call.Arguments[1], func(n ast.Node) bool {
		if id, ok := n.(*ast.IdentifierNode); ok {
			mask |= s.refs[id]
			delete(s.refs, id)
			if id.Value == "p" || id.Value == "c" {
				bases = append(bases, id)
			}
		}
		return false
	})
	for _, id := range bases {
		s.bases[id] = mask
	}
}

type tierBasePatcher struct{ scopes *tierScopes }

func (p tierBasePatcher) Visit(node *ast.Node) {
	id, ok := (*node).(*ast.IdentifierNode)
	if !ok || p.scopes.tiers < 2 || p.scopes.largest != p.scopes.tiers {
		return
	}
	s := p.scopes
	mask, ok := s.bases[id]
	if !ok {
		return
	}
	for _, bit := range s.refs {
		s.shared |= bit
	}
	s.refs = nil
	mask |= s.shared
	if mask == s.all {
		return
	}
	ast.Patch(node, &ast.CallNode{
		Callee: &ast.IdentifierNode{Value: "_tier_base"},
		Arguments: []ast.Node{
			id, &ast.IntegerNode{Value: mask}, &ast.BoolNode{Value: id.Value == "c"},
		},
	})
}
