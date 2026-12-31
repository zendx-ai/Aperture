package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/persona"
)

const personaChromiumEngineName = "aperture-persona-chromium"

// personaBuildPin names the file that binds a saved profile to one exact build.
const personaBuildPin = ".aperture-persona-build"

// PersonaPatchAdmission records whether each upstream or owned patch entered a
// persona-chromium build, with license provenance and rationale.
type PersonaPatchAdmission struct {
	Name    string `json:"name"`
	Action  string `json:"action"` // "included" | "modified" | "excluded"
	License string `json:"license"`
	SHA256  string `json:"sha256,omitempty"`
	Reason  string `json:"reason"`
}

// personaChromiumReceipt implements the schema-v3 receipt format extending
// ADR 0004 for owned C++ stealth Chromium distributions.
type personaChromiumReceipt struct {
	SchemaVersion         int                     `json:"schemaVersion"`
	Engine                string                  `json:"engine"`
	Version               string                  `json:"version"`
	Platform              string                  `json:"platform"`
	Executable            string                  `json:"executable"`
	Bundle                string                  `json:"bundle"`
	BundleManifestSHA256  string                  `json:"bundleManifestSha256"`
	SourceSHA256          string                  `json:"sourceSha256"`
	PatchSeriesSHA256     string                  `json:"patchSeriesSha256"`
	RecipeSHA256          string                  `json:"recipeSha256"`
	LicenseManifestSHA256 string                  `json:"licenseManifestSha256"`
	BuildID               string                  `json:"buildId"`
	PatchManifest         []PersonaPatchAdmission `json:"patchManifest"`
}

type personaChromiumIdentity struct {
	SchemaVersion         int    `json:"schemaVersion"`
	Engine                string `json:"engine"`
	Version               string `json:"version"`
	Platform              string `json:"platform"`
	Executable            string `json:"executable"`
	Bundle                string `json:"bundle"`
	BundleManifestSHA256  string `json:"bundleManifestSha256"`
	SourceSHA256          string `json:"sourceSha256"`
	PatchSeriesSHA256     string `json:"patchSeriesSha256"`
	RecipeSHA256          string `json:"recipeSha256"`
	LicenseManifestSHA256 string `json:"licenseManifestSha256"`
}

func personaChromiumRoot(dataDir string) string {
	return filepath.Join(dataDir, "engines", "persona-chromium")
}

func (r personaChromiumReceipt) metadataFiles() []string {
	return []string{"build-receipt.json", "bundle-manifest.json", "build-recipe.json", "license-manifest.json", r.Bundle}
}

func (r personaChromiumReceipt) toPinned() pinnedBundleReceipt {
	return pinnedBundleReceipt{
		SchemaVersion: r.SchemaVersion,
		Version:       r.Version,
		Platform:      r.Platform,
		Executable:    r.Executable,
		Bundle:        r.Bundle,
		BuildID:       r.BuildID,
		MetadataFiles: r.metadataFiles(),
	}
}

func personaChromiumSpec() pinnedBundleSpec {
	return pinnedBundleSpec{
		label:         "persona-chromium",
		rootDir:       personaChromiumRoot,
		pinFilename:   ".aperture-persona-build",
		pinTempPrefix: ".persona-pin-",
		setupHint: func(platform string) string {
			return fmt.Sprintf("install a verified persona-chromium build for %s with setup-persona-chromium", platform)
		},
		verifyErrorText:         "persona-chromium build failed full verification; reinstall with setup-persona-chromium",
		existingVerifyErrorText: "existing persona-chromium build failed verification; preserve it and install a fresh verified build",
		readReceipt: func(root string) (pinnedBundleReceipt, []byte, error) {
			r, manifest, err := readPersonaChromiumReceipt(root)
			if err != nil {
				return pinnedBundleReceipt{}, nil, err
			}
			return r.toPinned(), manifest, nil
		},
		hostMatch: func(r pinnedBundleReceipt) error {
			host, err := engineHostPlatform()
			if err != nil {
				return err
			}
			if r.Platform != host {
				return fmt.Errorf("persona-chromium build targets %s, but this host is %s", r.Platform, host)
			}
			return nil
		},
	}
}

func (r personaChromiumReceipt) validate() error {
	layout, known := bundleLayoutsFor(r.Version)[r.Platform]
	if r.SchemaVersion != 3 || r.Engine != personaChromiumEngineName || !known {
		return errors.New("persona-chromium receipt must use schemaVersion 3, engine aperture-persona-chromium, and a known platform")
	}
	if _, ok := parseVersionMajor(r.Version); !ok {
		return errors.New("persona-chromium receipt version must be a valid Chromium version")
	}
	if r.Bundle != layout.bundle || r.Executable != layout.executable {
		return errors.New("persona-chromium receipt bundle or executable does not match platform layout")
	}
	for _, digest := range []string{r.BundleManifestSHA256, r.SourceSHA256, r.PatchSeriesSHA256, r.RecipeSHA256, r.LicenseManifestSHA256, r.BuildID} {
		if !isDigest(digest) {
			return errors.New("persona-chromium receipt contains an invalid SHA-256 digest")
		}
	}
	if len(r.PatchManifest) == 0 {
		return errors.New("persona-chromium receipt must include a non-empty patchManifest")
	}
	for _, p := range r.PatchManifest {
		if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.License) == "" || strings.TrimSpace(p.Reason) == "" {
			return errors.New("persona-chromium patchManifest entry is incomplete")
		}
		if p.Action != "included" && p.Action != "modified" && p.Action != "excluded" {
			return fmt.Errorf("persona-chromium patch %s has invalid action %q", p.Name, p.Action)
		}
		if p.Action != "excluded" && p.SHA256 != "" && !isDigest(p.SHA256) {
			return fmt.Errorf("persona-chromium patch %s has invalid digest", p.Name)
		}
	}
	ident := personaChromiumIdentity{
		SchemaVersion:         r.SchemaVersion,
		Engine:                r.Engine,
		Version:               r.Version,
		Platform:              r.Platform,
		Executable:            r.Executable,
		Bundle:                r.Bundle,
		BundleManifestSHA256:  r.BundleManifestSHA256,
		SourceSHA256:          r.SourceSHA256,
		PatchSeriesSHA256:     r.PatchSeriesSHA256,
		RecipeSHA256:          r.RecipeSHA256,
		LicenseManifestSHA256: r.LicenseManifestSHA256,
	}
	encoded, err := json.Marshal(ident)
	if err != nil || sha256Hex(encoded) != r.BuildID {
		return errors.New("persona-chromium buildId does not match receipt identity fields")
	}
	return nil
}

func parseVersionMajor(version string) (int, bool) {
	majorStr, _, _ := strings.Cut(strings.TrimSpace(version), ".")
	if majorStr == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(majorStr); i++ {
		if majorStr[i] < '0' || majorStr[i] > '9' {
			return 0, false
		}
		n = n*10 + int(majorStr[i]-'0')
	}
	return n, n > 0
}

func readPersonaChromiumReceipt(root string) (personaChromiumReceipt, []byte, error) {
	var receipt personaChromiumReceipt
	data, err := readBundleMetadata(filepath.Join(root, "build-receipt.json"), 1<<20)
	if err != nil {
		return receipt, nil, err
	}
	if json.Unmarshal(data, &receipt) != nil {
		return receipt, nil, errors.New("persona-chromium build-receipt.json is invalid JSON")
	}
	if err := receipt.validate(); err != nil {
		return receipt, nil, err
	}
	recipe, err := readBundleMetadata(filepath.Join(root, "build-recipe.json"), 1<<20)
	if err != nil || sha256Hex(recipe) != receipt.RecipeSHA256 {
		return receipt, nil, errors.New("persona-chromium build-recipe.json failed checksum verification")
	}
	lic, err := readBundleMetadata(filepath.Join(root, "license-manifest.json"), 1<<20)
	if err != nil || sha256Hex(lic) != receipt.LicenseManifestSHA256 {
		return receipt, nil, errors.New("persona-chromium license-manifest.json failed checksum verification")
	}
	manifest, err := readBundleMetadata(filepath.Join(root, "bundle-manifest.json"), 16<<20)
	if err != nil || sha256Hex(manifest) != receipt.BundleManifestSHA256 {
		return receipt, nil, errors.New("persona-chromium bundle-manifest.json failed checksum verification")
	}
	return receipt, manifest, nil
}

// SetupPersonaChromium verifies and installs an immutable schema-v3
// persona-chromium build under <dataDir>/engines/persona-chromium/builds/<id>.
func SetupPersonaChromium(ctx context.Context, dataDir, exportDir string) (string, error) {
	return setupPinnedBundle(ctx, personaChromiumSpec(), dataDir, exportDir)
}

func inspectPersonaChromiumPath(ctx context.Context, dataDir string) (string, string, string, error) {
	spec := personaChromiumSpec()
	buildID, _, err := selectPinnedBuild(spec, dataDir, "")
	if err != nil {
		return "", "", "", err
	}
	return pinnedBuildPath(ctx, spec, dataDir, buildID, false)
}

func preparePersonaChromiumProfileLaunch(ctx context.Context, dataDir, profileDir string) (string, string, string, error) {
	spec := personaChromiumSpec()
	buildID, newPin, err := selectPinnedBuild(spec, dataDir, profileDir)
	if err != nil {
		return "", "", "", err
	}
	path, version, resolvedID, err := pinnedBuildPath(ctx, spec, dataDir, buildID, true)
	if err != nil {
		return "", "", "", err
	}
	if newPin && profileDir != "" {
		if err := pinProfileBuild(spec, profileDir, resolvedID); err != nil {
			return "", "", "", err
		}
	}
	return path, version, resolvedID, nil
}

// ProfileEngines reports the build each pinned profile would use using its
// declared engine kind (never guessing from files on disk). Receipt checks are
// shared by build within this snapshot; full bundle hashing happens at launch.
func (r *Runtime) ProfileEngines(ctx context.Context, profiles map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	statuses := map[string]domain.EngineAvailability{}
	builds := map[string]domain.EngineAvailability{}
	spec := personaChromiumSpec()
	for id, ref := range profiles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ref.Engine != domain.EngineChromiumPersona {
			statuses[id] = domain.EngineAvailability{Reason: "This engine has no installable build."}
			continue
		}
		buildID, _, err := selectPinnedBuild(spec, r.dataDir, ref.Dir)
		if err != nil {
			statuses[id] = domain.EngineAvailability{Reason: err.Error()}
			continue
		}
		status, checked := builds[buildID]
		if !checked {
			_, version, _, err := pinnedBuildPath(ctx, spec, r.dataDir, buildID, false)
			status.Available = err == nil
			if err != nil {
				status.Reason = err.Error()
			} else {
				status.Version = &version
			}
			builds[buildID] = status
		}
		statuses[id] = status
	}
	return statuses, nil
}

func resolveEffectivePersonaPolicy(p domain.Profile) domain.PersonaPolicy {
	if p.Persona != nil {
		return *p.Persona
	}
	return domain.PersonaPolicy{
		Class: domain.PersonaHostSameClass,
		Noise: domain.NoiseProfile,
		GPU:   domain.GPUHost,
	}
}

func compilePersonaChromiumArgs(dataDir string, in domain.RuntimeLaunch, engineVersion string) ([]string, string, error) {
	eff := resolveEffectivePersonaPolicy(in.Profile)
	var doc *persona.PersonaDocument
	if eff.Ref != nil && eff.Ref.ID != "" {
		loaded, err := persona.NewStore(dataDir).Load(eff.Ref.ID, max(1, eff.Ref.Revision))
		if err != nil {
			return nil, "", failure("PERSONA_UNAVAILABLE", "Referenced persona document could not be loaded: "+err.Error())
		}
		if eff.Ref.Digest != "" && loaded.Digest != eff.Ref.Digest {
			return nil, "", failure("PERSONA_DIGEST_MISMATCH", "Referenced persona document digest no longer matches the profile.")
		}
		doc = loaded
	}
	major, _ := parseVersionMajor(engineVersion)
	findings := persona.Lint(doc, eff, in.Profile.Engine, major, runtime.GOOS, in.VerifiedProxyExitIP != "")
	for _, f := range findings {
		if f.Severity == "error" {
			return nil, "", failure("PERSONA_LINT_BLOCKED", f.Code+": "+f.Message)
		}
	}
	spec, err := persona.CompileChromium(doc, eff, in.Profile, in.VerifiedProxyExitIP)
	if err != nil {
		return nil, "", failure("PERSONA_COMPILE_FAILED", err.Error())
	}
	return spec.Args, spec.PersonaDigest, nil
}
