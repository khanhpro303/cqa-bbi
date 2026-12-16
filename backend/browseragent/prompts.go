package browseragent

import _ "embed"

//go:embed prompts/planner.md
var plannerPrompt string

//go:embed prompts/executor.md
var executorPrompt string

//go:embed prompts/verifier.md
var verifierPrompt string
