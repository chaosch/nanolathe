package cob

// ClampStaleHandleCeiling rewrites an exact stale handle-ceiling word inside
// the live thread stacks. A retail save resumes a sleeping thread at its saved
// PC, so the script prologue that reads script port 70 never runs again and the
// ceiling captured by the writing engine survives every wake: the cluster scan
// then keeps walking the old range. Only exact matches are replaced, so piece
// indices, health words and fixed-point coordinates stay untouched.
//
// Retention is monotone and never raises the stale word: a thread that already
// captured a smaller ceiling is left alone, because every live handle is below
// the caller's converged ceiling by construction.
func (v *VM) ClampStaleHandleCeiling(stale, ceiling int32) int {
	if v == nil || stale <= 0 || ceiling <= 0 || stale <= ceiling {
		return 0
	}
	changed := 0
	for i := range v.Threads {
		t := &v.Threads[i]
		if t.Status == ThreadIdle {
			continue
		}
		top := t.SP
		if top > len(t.Stack) {
			top = len(t.Stack)
		}
		for j := 0; j < top; j++ {
			if t.Stack[j] == stale {
				t.Stack[j] = ceiling
				changed++
			}
		}
	}
	return changed
}
