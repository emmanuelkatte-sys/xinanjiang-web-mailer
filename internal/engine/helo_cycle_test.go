package engine

import "testing"

func newTestFrontend(period int) *Frontend {
	cfg := TaskConfig{
		Mode:      "特快",
		TimeoutS:  10,
		PoolQuota: period,
		HELO: HELOCfg{
			Mode:    "随机真域名",
			Domains: []string{"a.example.jp", "b.example.jp", "c.example.jp", "d.example.jp"},
		},
	}
	return NewFrontend(cfg)
}

// TestHELOCycle 对齐原版 取线程HELO：每 period 封换一次 HELO。
func TestHELOCycle(t *testing.T) {
	cases := []struct {
		period int
		want   []int // 每封所属的 HELO 代次（0,0,1,1,2...）
	}{
		{2, []int{0, 0, 1, 1, 2}},
		{3, []int{0, 0, 0, 1, 1}},
		{1, []int{0, 1, 2, 3, 4}},
	}
	for _, c := range cases {
		f := newTestFrontend(c.period)
		seen := map[string]int{}
		var got []int
		var first string
		for i := 0; i < len(c.want); i++ {
			h := f.nextHELO()
			if _, ok := seen[h]; !ok {
				seen[h] = len(seen)
			}
			if i == 0 {
				first = h
			}
			got = append(got, seen[h])
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Fatalf("period=%d 第 %d 封 HELO 代次期望 %d，实际 %d（序列 %v，首个 %s）",
					c.period, i+1, c.want[i], got[i], got, first)
			}
		}
		if _, n := f.HELOStats(); n != int64(len(c.want)) {
			t.Fatalf("period=%d 计数期望 %d，实际 %d", c.period, len(c.want), n)
		}
	}
}

// TestHELOCycleStableWithinPeriod 同周期内 HELO 必须完全一致（连接池复用前提）。
func TestHELOCycleStableWithinPeriod(t *testing.T) {
	f := newTestFrontend(50)
	first := f.nextHELO()
	for i := 0; i < 49; i++ {
		if got := f.nextHELO(); got != first {
			t.Fatalf("第 %d 封 HELO 变化了：%s != %s", i+2, got, first)
		}
	}
	if got := f.nextHELO(); got == first {
		t.Fatalf("第 51 封应换 HELO，仍是 %s", got)
	}
}
