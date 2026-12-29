package memgate

import "math"

// ZeroFailUpper 返回 n 次全过时，真实失败率的单侧 95% 上界。
func ZeroFailUpper(n int) float64 { return 1 - math.Pow(0.05, 1/float64(n)) }

// AtMost 返回 n 次独立运行、单次失败率 p 时，失败次数不超过 k 的概率。
func AtMost(n, k int, p float64) float64 {
	sum := 0.0
	for i := 0; i <= k; i++ {
		lg := func(x int) float64 { v, _ := math.Lgamma(float64(x + 1)); return v }
		sum += math.Exp(lg(n) - lg(i) - lg(n-i) + float64(i)*math.Log(p) + float64(n-i)*math.Log(1-p))
	}
	return sum
}
