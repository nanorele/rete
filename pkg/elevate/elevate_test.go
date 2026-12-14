package elevate

import (
	"slices"
	"testing"
)

func TestHasArg(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
		ok   bool
	}{
		{"nil slice", nil, "-x", false},
		{"present first", []string{"-x", "-y"}, "-x", true},
		{"present last", []string{"-y", "-x"}, "-x", true},
		{"absent", []string{"-y", "-z"}, "-x", false},
		{"case sensitive", []string{"-X"}, "-x", false},
		{"prefix is not a match", []string{"-xx"}, "-x", false},
		{"substring is not a match", []string{"--mitm-start-now"}, "--mitm-start", false},
		{"empty needle absent", []string{"-x"}, "", false},
		{"empty needle present", []string{"-x", ""}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasArg(tt.args, tt.want); got != tt.ok {
				t.Fatalf("hasArg(%q, %q) = %v, want %v", tt.args, tt.want, got, tt.ok)
			}
		})
	}
}

func TestArgsAppendsOnlyMissingNonEmptyExtras(t *testing.T) {
	base := []string{"--a", "--b"}
	got := Args(base, "", "--b", "--c", "--c")
	if want := []string{"--a", "--b", "--c"}; !slices.Equal(got, want) {
		t.Fatalf("Args = %q, want %q", got, want)
	}
	if want := []string{"--a", "--b"}; !slices.Equal(base, want) {
		t.Fatalf("base mutated: %q", base)
	}
	if got := Args(nil); len(got) != 0 {
		t.Fatalf("Args(nil) = %q, want empty", got)
	}
}

func TestErrDeniedCarriesMessage(t *testing.T) {
	if ErrDenied == nil || ErrDenied.Error() == "" {
		t.Fatal("ErrDenied must carry a message")
	}
}
