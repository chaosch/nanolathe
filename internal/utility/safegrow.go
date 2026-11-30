package utility

func SafeGrow1[S ~[]E, E any](s S, n int) S {
	if cap(s) >= n {
		return s[:n]
	}
	// 使用 Go 原生 append 扩容策略，绝不瞎指定步长
	newSlice := make([]E, len(s), n)
	copy(newSlice, s)
	return newSlice
}
