package locales

import "testing"

func TestRevealInFileManagerByPlatform(t *testing.T) {
	cases := []struct {
		goos string
		want string
	}{
		{"darwin", ShowInFinder()},
		{"windows", ShowInExplorer()},
		{"linux", ShowInFileManager()},
	}
	for _, tc := range cases {
		if got := revealInFileManager(tc.goos); got != tc.want {
			t.Errorf("revealInFileManager(%q) = %q, want %q", tc.goos, got, tc.want)
		}
	}
}
