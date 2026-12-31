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
		"aperture_bind", "aperture_cache_stats", "aperture_capture", "aperture_challenge", "aperture_checkpoint",
		"aperture_cleanup_plan", "aperture_clone_warm", "aperture_collect",
		"aperture_collection_records", "aperture_console", "aperture_control",
		"aperture_create_profile", "aperture_downloads", "aperture_evaluate",
		"aperture_export", "aperture_fetch", "aperture_health", "aperture_import_persona",
		"aperture_lint_persona", "aperture_list_extensions", "aperture_list_personas", "aperture_network", "aperture_observe",
		"aperture_open", "aperture_operations", "aperture_page_loading", "aperture_persona_presets", "aperture_propose_write",
		"aperture_proxy", "aperture_restart",
		"aperture_rows", "aperture_run", "aperture_run_output",
		"aperture_save_task", "aperture_screenshot", "aperture_set_input_mode",
		"aperture_start", "aperture_tasks", "aperture_upload",
		"aperture_verify_write", "aperture_wait_for_challenge", "aperture_workspace",
	}
}
