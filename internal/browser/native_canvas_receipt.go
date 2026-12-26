package browser

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type nativeCanvasReceipt struct {
	SchemaVersion        int    `json:"schemaVersion"`
	Engine               string `json:"engine"`
	Version              string `json:"version"`
	Platform             string `json:"platform"`
	Executable           string `json:"executable"`
	Bundle               string `json:"bundle"`
	BundleManifestSHA256 string `json:"bundleManifestSha256"`
	SourceSHA256         string `json:"sourceSha256"`
	CanvasPatchSHA256    string `json:"canvasPatchSha256"`
	BuildID              string `json:"buildId,omitempty"`
	RecipeSHA256         string `json:"recipeSha256,omitempty"`
}

func readNativeCanvasReceipt(root string) (nativeCanvasReceipt, []byte, error) {
	var receipt nativeCanvasReceipt
	data, err := readNativeCanvasMetadata(filepath.Join(root, "build-receipt.json"), 1<<20)
	if err != nil {
		return receipt, nil, err
	}
	if len(data) > 1<<20 || json.Unmarshal(data, &receipt) != nil {
		return receipt, nil, errors.New("native engine receipt is invalid")
	}
	if err := receipt.validateHeader(); err != nil {
		return receipt, nil, err
	}
	if receipt.hasLayout() {
		if err := verifyNativeCanvasRecipe(root, receipt); err != nil {
			return receipt, nil, err
		}
	}
	manifest, err := readNativeCanvasMetadata(filepath.Join(root, "bundle-manifest.json"), 16<<20)
	if err != nil {
		if receipt.hasLayout() {
			return receipt, nil, errors.New("native engine bundle manifest failed its checksum")
		}
		return receipt, nil, err
	}
	if len(manifest) > 16<<20 || sha256Hex(manifest) != receipt.BundleManifestSHA256 {
		return receipt, nil, errors.New("native engine bundle manifest failed its checksum")
	}
	return receipt, manifest, nil
}

func isDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

func sha256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

type nativeCanvasRecipePins struct {
	inputsFile      string
	inputsCanonical string
	gnArgs          []string
}

// Only reviewed recipes can become installable builds. Other platform layouts
// are recognized so future exporters can be added without guessing paths, but
// they remain unavailable until their exact inputs and GN arguments are pinned.
var nativeCanvasReviewedRecipes = map[string]nativeCanvasRecipePins{
	"darwin-amd64": {
		inputsFile:      "d85b72720ef7b734113f3a43460a4aa96f0b805cf1c74369f7f23b654b264dd2",
		inputsCanonical: "e5696f7fea09022a8e5a647187ac7c1cccdd0193b0198d1ffa2076479642ed80",
		gnArgs: []string{
			"c38849c0df6ae1e473eb12d15a9f451ab9e1af11306fce5dc7f5133d38aac1ee", // original Intel build
			"aeedf91ffe4a9b1fc797ec9ecb2657976676ad5c717c4dc8409ae506722c7cb7", // separate release build
		},
	},
	"darwin-arm64": {
		inputsFile:      "f4800fbc835810c80762c6875d31bb6e614f9a0cb1a64ddee3aca88cb2a3cd02",
		inputsCanonical: "aecdfcd979ef08ba7a1d7c5fa3008700a4ac2b90ac955642b5063531055cdff6",
		gnArgs:          []string{"8f5ebf75ced9f6269f545822852ab1ed9680b5948941ab542532b39981717bbb"},
	},
}

// The field order defines the v2 build identity. Keep it fixed for exporters
// and future schema readers. V1 build IDs remain their manifest digests.
type nativeCanvasIdentity struct {
	SchemaVersion        int    `json:"schemaVersion"`
	Engine               string `json:"engine"`
	Version              string `json:"version"`
	Platform             string `json:"platform"`
	Executable           string `json:"executable"`
	Bundle               string `json:"bundle"`
	BundleManifestSHA256 string `json:"bundleManifestSha256"`
	SourceSHA256         string `json:"sourceSha256"`
	CanvasPatchSHA256    string `json:"canvasPatchSha256"`
	RecipeSHA256         string `json:"recipeSha256"`
}

func (receipt nativeCanvasReceipt) hasLayout() bool { return receipt.SchemaVersion == 2 }

func (receipt nativeCanvasReceipt) buildID() string {
	if receipt.hasLayout() {
		return receipt.BuildID
	}
	return receipt.BundleManifestSHA256
}

func (receipt nativeCanvasReceipt) pointerName() string {
	if receipt.hasLayout() {
		return "current." + receipt.Platform
	}
	return "current"
}

func (receipt nativeCanvasReceipt) metadataFiles() []string {
	names := []string{"build-receipt.json", "bundle-manifest.json", receipt.Bundle}
	if receipt.hasLayout() {
		names = append(names, "build-recipe.json")
	}
	return names
}

func (receipt nativeCanvasReceipt) validateHeader() error {
	layout, known := nativeCanvasPlatforms[receipt.Platform]
	common := known && receipt.Engine == "aperture-native-canvas" && receipt.Version == nativeCanvasVersion && receipt.Bundle == layout.bundle && receipt.Executable == layout.executable && receipt.SourceSHA256 == nativeCanvasSource && receipt.CanvasPatchSHA256 == nativeCanvasPatch && isDigest(receipt.BundleManifestSHA256)
	if receipt.hasLayout() {
		if !common || !isDigest(receipt.RecipeSHA256) || !isDigest(receipt.BuildID) {
			return errors.New("native engine v2 receipt does not match the supported source, patch or platform layout")
		}
	} else if receipt.SchemaVersion != 1 || receipt.Platform != "darwin-amd64" || !common {
		return errors.New("native engine receipt does not match the supported source, patch and platform")
	}
	return nil
}

func verifyNativeCanvasRecipe(root string, receipt nativeCanvasReceipt) error {
	recipe, err := readNativeCanvasMetadata(filepath.Join(root, "build-recipe.json"), 1<<20)
	if err != nil || sha256Hex(recipe) != receipt.RecipeSHA256 {
		return errors.New("native engine build recipe failed verification")
	}
	var fields struct {
		SchemaVersion         int             `json:"schemaVersion"`
		Platform              string          `json:"platform"`
		Version               string          `json:"version"`
		SourceSHA256          string          `json:"sourceSha256"`
		CanvasPatchSHA256     string          `json:"canvasPatchSha256"`
		GNArgsSHA256          string          `json:"gnArgsSha256"`
		InputsSHA256          string          `json:"inputsSha256"`
		Inputs                json.RawMessage `json:"inputs"`
		DeclaredRecipePatches json.RawMessage `json:"declaredRecipePatches"`
		Configuration         struct {
			GNArgs string `json:"gnArgs"`
		} `json:"configuration"`
	}
	if json.Unmarshal(recipe, &fields) != nil || fields.SchemaVersion != 2 ||
		fields.Platform != receipt.Platform || fields.Version != receipt.Version ||
		fields.SourceSHA256 != receipt.SourceSHA256 || fields.CanvasPatchSHA256 != receipt.CanvasPatchSHA256 ||
		!isDigest(fields.GNArgsSHA256) || sha256Hex([]byte(fields.Configuration.GNArgs)) != fields.GNArgsSHA256 {
		return errors.New("native engine build recipe is incomplete or inconsistent")
	}
	pins, reviewed := nativeCanvasReviewedRecipes[receipt.Platform]
	if !reviewed {
		return fmt.Errorf("native engine has no reviewed build recipe for %s", receipt.Platform)
	}
	var canonicalInputs map[string]any
	if json.Unmarshal(fields.Inputs, &canonicalInputs) != nil || canonicalInputs == nil {
		return errors.New("native engine recipe inputs are invalid")
	}
	canonicalBytes, err := json.Marshal(canonicalInputs)
	if err != nil || sha256Hex(canonicalBytes) != pins.inputsCanonical ||
		fields.InputsSHA256 != pins.inputsFile || !slices.Contains(pins.gnArgs, fields.GNArgsSHA256) {
		return errors.New("native engine recipe differs from reviewed platform inputs")
	}
	var inputs struct {
		Platform string `json:"platform"`
		Version  string `json:"version"`
		Source   struct {
			SHA256 string `json:"sha256"`
		} `json:"source"`
		CanvasPatch struct {
			SHA256 string `json:"sha256"`
		} `json:"canvasPatch"`
	}
	var patches []struct {
		SHA256 string `json:"sha256"`
	}
	if json.Unmarshal(fields.Inputs, &inputs) != nil || inputs.Platform != receipt.Platform || inputs.Version != receipt.Version ||
		inputs.Source.SHA256 != receipt.SourceSHA256 || inputs.CanvasPatch.SHA256 != receipt.CanvasPatchSHA256 ||
		json.Unmarshal(fields.DeclaredRecipePatches, &patches) != nil || len(patches) == 0 {
		return errors.New("native engine recipe inputs do not match the selected platform")
	}
	ownedPatch := false
	for _, patch := range patches {
		if !isDigest(patch.SHA256) {
			return errors.New("native engine recipe contains an invalid patch digest")
		}
		if patch.SHA256 == receipt.CanvasPatchSHA256 {
			ownedPatch = true
		}
	}
	if !ownedPatch {
		return errors.New("native engine recipe omits the owned Canvas patch")
	}
	identity := nativeCanvasIdentity{
		receipt.SchemaVersion, receipt.Engine, receipt.Version, receipt.Platform,
		receipt.Executable, receipt.Bundle, receipt.BundleManifestSHA256,
		receipt.SourceSHA256, receipt.CanvasPatchSHA256, receipt.RecipeSHA256,
	}
	encoded, err := json.Marshal(identity)
	if err != nil || sha256Hex(encoded) != receipt.BuildID {
		return errors.New("native engine build identity failed verification")
	}
	return nil
}
