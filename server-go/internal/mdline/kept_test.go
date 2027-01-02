package mdline

import "testing"

func TestKept(t *testing.T) {
	for s, want := range map[string]string{
		"**结论**： - **苹果和梨都已经买好**（两斤，一共 1.5 元…":   "结论：苹果和梨都已经买好（两斤，一共 1.5 元…",
		"**Fruit** - **apples**：5:30 已送到…":       "Fruit · apples：5:30 已送到…",
		"装好了（**`v1.2.3`**），还有 **6 张图** 和 **说…":   "装好了（v1.2.3），还有 6 张图 和 说…",
		"没改 [list.txt](file:///Users/me/some/p…": "没改 list.txt…",
		"在 `fix/a_b…":          "在 fix/a_b…",
		"Booked the 9:00 one.": "Booked the 9:00 one.",
		"a_b_c - 2 * 3…":       "a_b_c - 2 * 3…",
		"":                     "",
	} {
		if got := Kept(s); got != want {
			t.Errorf("%q:\n got %q\nwant %q", s, got, want)
		}
		if again := Kept(want); again != want {
			t.Errorf("%q a second time: %q", want, again)
		}
	}
}
