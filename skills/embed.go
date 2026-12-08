// Package skills carries the agent skill inside the abacus binary, so the skill an agent reads always
// matches the abacus that prints it.
package skills

import _ "embed"

// Abacus is skills/abacus/SKILL.md.
//
//go:embed abacus/SKILL.md
var Abacus string
