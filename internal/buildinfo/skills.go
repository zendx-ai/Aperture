package buildinfo

// ShippedSkills is the complete allowlist of maintained agent skill inputs.
// Operator-installed skills and private notes must never enter a source bundle.
func ShippedSkills() []string {
	return []string{
		".agents/skills/aperture-browser/SKILL.md",
		".agents/skills/aperture-browser/references/full-feature-recipes.md",
		".agents/skills/aperture-browser/references/mcp-tools.md",
		".agents/skills/aperture-tasks/SKILL.md",
	}
}
