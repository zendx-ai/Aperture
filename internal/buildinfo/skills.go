package buildinfo

// ShippedSkills is the complete allowlist of maintained agent skill inputs.
// Operator-installed skills and private notes must never enter a source bundle.
func ShippedSkills() []string {
	return []string{
		".agents/skills/aperture-browser/SKILL.md",
		".agents/skills/aperture-browser/references/full-feature-recipes.md",
		".agents/skills/aperture-browser/references/mcp-tools.md",
		".agents/skills/aperture-browser/references/page-loading.md",
		".agents/skills/aperture-tasks/SKILL.md",
	}
}

// ShippedMCPTools is the sorted release contract for CLI and desktop builds.
// Both the in-memory server test and the packaged smoke check compare the
// actual registered tools against this independent list.
func ShippedMCPTools() []string {
	return []string{
		"aperture_act", "aperture_attention", "aperture_batch",
		"aperture_bind", "aperture_capture", "aperture_challenge", "aperture_checkpoint", "aperture_collect",
		"aperture_collection_records", "aperture_console", "aperture_control",
		"aperture_create_profile", "aperture_downloads", "aperture_evaluate",
		"aperture_export", "aperture_network", "aperture_observe",
		"aperture_open", "aperture_operations", "aperture_propose_write",
		"aperture_proxy",
		"aperture_rows", "aperture_run", "aperture_run_output",
		"aperture_save_task", "aperture_screenshot", "aperture_set_input_mode",
		"aperture_start", "aperture_tasks", "aperture_upload",
		"aperture_verify_write", "aperture_workspace",
	}
}
