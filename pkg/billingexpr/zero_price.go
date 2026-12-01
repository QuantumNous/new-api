package billingexpr

// PricesAtZero reports whether the expression yields zero for every token
// usage, which is what makes a tiered_expr model genuinely free.
//
// The pre-consume estimate runs with completion, cache and media tokens at
// zero, so a zero estimate alone does not prove the model is free: an
// expression such as `tier("base", c * 2)` also estimates to zero and then
// charges for completion at settlement. Each token dimension is therefore
// probed on its own at a small and a large magnitude (so both sides of a
// `len` condition are exercised), and once more with every dimension set
// together (so an expression that only charges on a combination, such as
// `min(p, c)`, is not mistaken for free). A probe error keeps the balance
// gate, because refusing to exempt the request is the safe direction.
//
// An expression whose cost cancels only at a particular mix of several
// dimensions can still pass; it is then served without the wallet check and
// charged at settlement. Keeping free models to `p * 0 + c * 0` or a
// constant zero avoids that corner entirely.
func PricesAtZero(exprStr, hash string, request RequestInput) bool {
	for _, v := range [...]float64{1, 1e9} {
		probes := [...]TokenParams{
			{P: v},
			{C: v},
			{Len: v},
			{CR: v},
			{CC: v},
			{CC1h: v},
			{CC12h: v},
			{Img: v},
			{ImgCR: v},
			{ImgO: v},
			{AI: v},
			{AO: v},
			{P: v, C: v, Len: v, CR: v, CC: v, CC1h: v, CC12h: v, Img: v, ImgCR: v, ImgO: v, AI: v, AO: v},
		}
		for _, params := range probes {
			cost, _, err := RunExprByHashWithRequest(exprStr, hash, params, request)
			if err != nil || cost != 0 {
				return false
			}
		}
	}
	return true
}
