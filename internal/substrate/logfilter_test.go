package substrate

import "testing"

// TestLogFilterMatchesLikeKubectlAte follows kubectl ate's logLineFilter:
// lifecycle events carry no container, _sandbox is shown only by name.
func TestLogFilterMatchesLikeKubectlAte(t *testing.T) {
	for _, tc := range []struct {
		f                        LogFilter
		lifecycle, main, sandbox bool
	}{
		{LogFilter{}, true, true, false},
		{LogFilter{Source: LogContainers}, false, true, false},
		{LogFilter{Source: LogLifecycle}, true, false, false},
		{LogFilter{Container: "main"}, false, true, false},
		{LogFilter{Container: SandboxContainer}, false, false, true},
		{LogFilter{Source: LogContainers, Container: "main"}, false, true, false},
	} {
		if got := tc.f.Matches(""); got != tc.lifecycle {
			t.Errorf("%+v lifecycle = %v", tc.f, got)
		}
		if got := tc.f.Matches("main"); got != tc.main {
			t.Errorf("%+v main = %v", tc.f, got)
		}
		if got := tc.f.Matches(SandboxContainer); got != tc.sandbox {
			t.Errorf("%+v _sandbox = %v", tc.f, got)
		}
	}
	if (LogFilter{Source: LogLifecycle, Container: "main"}).Problem() == nil {
		t.Error("lifecycle with a container is accepted")
	}
	if (LogFilter{Source: LogContainers, Container: "main"}).Problem() != nil {
		t.Error("containers with a container is refused")
	}
}
