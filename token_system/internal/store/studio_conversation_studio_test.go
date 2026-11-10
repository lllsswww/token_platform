package store

import "testing"

func TestEffectiveStudio(t *testing.T) {
	cases := []struct {
		name     string
		settings string
		turns    string
		want     string
	}{
		{
			name:     "legacy empty is image",
			settings: "",
			turns:    "[]",
			want:     "image",
		},
		{
			name:     "explicit chat",
			settings: `{"studio":"chat","model":"glm"}`,
			turns:    `[{"role":"user","kind":"text","text":"hi"}]`,
			want:     "chat",
		},
		{
			name:     "mis-tagged chat with image turns stays image",
			settings: `{"studio":"chat"}`,
			turns:    `[{"role":"assistant","kind":"images","model":"即梦AI-图片生成4.0","images":[{"src":"x"}]}]`,
			want:     "image",
		},
		{
			name:     "explicit image",
			settings: `{"studio":"image"}`,
			turns:    "[]",
			want:     "image",
		},
	}
	for _, tc := range cases {
		if got := EffectiveStudio(tc.settings, tc.turns); got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestHasImageTurns(t *testing.T) {
	if HasImageTurns(`[{"kind":"text"}]`) {
		t.Fatal("text only")
	}
	if !HasImageTurns(`[{"kind":"images"}]`) {
		t.Fatal("kind images")
	}
	if !HasImageTurns(`[{"images":[{"src":"a"}]}]`) {
		t.Fatal("images array")
	}
}
