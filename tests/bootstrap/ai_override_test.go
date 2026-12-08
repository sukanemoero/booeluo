package bootstrap

import (
	"strings"
	"testing"
)

func TestMakeAICheckOverridePrecedence(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, enabled := range []string{"false", "true"} {
		out, code := e.aiMake("", map[string]string{"BOOELUO_AI_ENABLED": enabled}, "-n", "ai-check", "COMPOSE_OVERRIDE=deploy/compose.override.yaml")
		line := composeLine(out, "run --build --rm --no-deps migrate -ai-check")
		ai := strings.Index(line, "-f deploy/compose.ai.yaml")
		local := strings.Index(line, "-f deploy/compose.override.yaml")
		if code != 0 || ai < 0 || local <= ai || strings.Count(line, "-f deploy/compose.ai.yaml") != 1 {
			t.Fatalf("enabled=%s: exit %d, command %q\n%s", enabled, code, line, out)
		}
	}
}
