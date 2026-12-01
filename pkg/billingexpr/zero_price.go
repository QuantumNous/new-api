package billingexpr

import (
	"github.com/expr-lang/expr/ast"
)

// PricesAtZero reports whether the expression is structurally priced at zero:
// it can only ever evaluate to zero, whatever the token usage, the wall clock
// or the request body are. That is what makes a tiered_expr model genuinely
// free.
//
// A zero estimate is not proof of a free model: the pre-consume estimate runs
// with completion, cache and media tokens at zero, so an expression such as
// `tier("base", c * 2)` also estimates to zero while charging for completion
// at settlement.
//
// The check reads the expression's structure rather than sampling it, because
// samples cannot prove a price away. A paid band can sit between any two
// sample points — `len > 1024 && len < 8192 ? tier("mid", p * 3) : tier("other", 0)`
// costs nothing at 0, 1 or 1e9 tokens yet charges a 2000-token request — and a
// time-gated price can be zero at pre-consume and positive at settlement, as
// in `tier("base", p * 2) * (hour("UTC") < 14 ? 0 : 1)`. Both would be served
// without the wallet check and charged afterwards. Only shapes whose zero is
// implied by the expression itself are exempted; everything else keeps the
// balance gate, which is the safe direction.
func PricesAtZero(exprStr, hash string) bool {
	entry, err := compileEntryFromCacheByHash(exprStr, hash)
	if err != nil {
		return false
	}
	return entry.zeroPriced
}

// alwaysZero reports whether node can only evaluate to zero.
func alwaysZero(node ast.Node) bool {
	switch n := node.(type) {
	case *ast.IntegerNode:
		return n.Value == 0
	case *ast.FloatNode:
		return n.Value == 0
	case *ast.UnaryNode:
		return (n.Operator == "-" || n.Operator == "+") && alwaysZero(n.Node)
	case *ast.BinaryNode:
		switch n.Operator {
		case "*":
			// A zero factor zeroes the product whatever the other factor is,
			// which is what lets a zero expression survive a time or request
			// multiplier such as `... * (hour("UTC") < 14 ? 0 : 1)`.
			return alwaysZero(n.Left) || alwaysZero(n.Right)
		case "+", "-":
			return alwaysZero(n.Left) && alwaysZero(n.Right)
		}
	case *ast.ConditionalNode:
		// Every branch has to be zero; the condition does not matter. This is
		// what keeps a time- or request-gated charge from being certified.
		return alwaysZero(n.Exp1) && alwaysZero(n.Exp2)
	case *ast.CallNode:
		return callAlwaysZero(n)
	case *ast.BuiltinNode:
		return builtinAlwaysZero(n)
	}
	return false
}

// callAlwaysZero reports whether a call to an environment function can only
// evaluate to zero.
func callAlwaysZero(call *ast.CallNode) bool {
	callee, ok := call.Callee.(*ast.IdentifierNode)
	if !ok {
		return false
	}
	return helperAlwaysZero(callee.Value, call.Arguments)
}

// builtinAlwaysZero reports whether a call expr resolves as a builtin can only
// evaluate to zero.
func builtinAlwaysZero(call *ast.BuiltinNode) bool {
	return helperAlwaysZero(call.Name, call.Arguments)
}

// helperAlwaysZero reports whether a call can only evaluate to zero. Only the
// helpers that simply return their argument are transparent: the date, header,
// param, usage and unknown helpers can return anything.
func helperAlwaysZero(name string, args []ast.Node) bool {
	switch name {
	case "tier":
		// tier(name, value) returns value.
		return len(args) == 2 && alwaysZero(args[1])
	case "fixed":
		// fixed(amount) returns amount * 1e6.
		return len(args) == 1 && alwaysZero(args[0])
	case "abs", "ceil", "floor":
		return len(args) == 1 && alwaysZero(args[0])
	case "min", "max":
		// Every argument must be zero, so `min(p, c)` stays gated.
		if len(args) == 0 {
			return false
		}
		for _, arg := range args {
			if !alwaysZero(arg) {
				return false
			}
		}
		return true
	}
	return false
}
