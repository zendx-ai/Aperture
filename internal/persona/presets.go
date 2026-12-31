package persona

import (
	"fmt"
	"slices"

	"aperture/internal/domain"
)

func builtinBrands(major int, full string) ([]UADataBrand, []UADataBrand) {
	m := fmt.Sprintf("%d", major)
	brands := []UADataBrand{
		{Brand: "Chromium", Version: m},
		{Brand: "Google Chrome", Version: m},
		{Brand: "Not)A;Brand", Version: "99"},
	}
	fullList := []UADataBrand{
		{Brand: "Chromium", Version: full},
		{Brand: "Google Chrome", Version: full},
		{Brand: "Not)A;Brand", Version: "99.0.0.0"},
	}
	return brands, fullList
}

var commonWebGL1Exts = []string{
	"ANGLE_instanced_arrays", "EXT_blend_minmax", "EXT_color_buffer_half_float",
	"EXT_texture_filter_anisotropic", "OES_element_index_uint", "OES_standard_derivatives",
	"OES_texture_float", "OES_texture_half_float", "OES_vertex_array_object",
	"WEBGL_compressed_texture_s3tc", "WEBGL_debug_renderer_info", "WEBGL_depth_texture",
	"WEBGL_lose_context",
}

var commonWebGL2Exts = []string{
	"EXT_color_buffer_float", "EXT_color_buffer_half_float", "EXT_float_blend",
	"EXT_texture_compression_bptc", "EXT_texture_filter_anisotropic", "OES_draw_buffers_indexed",
	"OES_texture_float_linear", "WEBGL_compressed_texture_s3tc", "WEBGL_debug_renderer_info",
	"WEBGL_lose_context",
}

var presetCatalog = []PersonaDocument{
	{
		SchemaVersion: DocumentSchemaVersion,
		ID:            "macos-arm64-chrome",
		Revision:      1,
		Name:          "macOS Apple Silicon (Chrome 150)",
		Provenance:    "preset:macos-arm64-chrome@1",
		CapturedAt:    "2026-12-30T00:00:00Z",
		Platform:      "darwin",
		Arch:          "arm64",
		OSVersion:     "15.5.0",
		Browser: func() BrowserConfig {
			brands, full := builtinBrands(150, "150.0.7871.186")
			return BrowserConfig{
				Brand:         "Google Chrome",
				Major:         150,
				FullVersion:   "150.0.7871.186",
				UserAgent:     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
				PlatformToken: "MacIntel",
				UAData:        UADataConfig{Brands: brands, FullVersionList: full, Platform: "macOS", PlatformVersion: "15.5.0", Architecture: "arm", Bitness: "64", Mobile: false},
			}
		}(),
		Screen:   ScreenConfig{Width: 1512, Height: 982, AvailWidth: 1512, AvailHeight: 944, DPR: 2, ColorDepth: 30, PointerPrimary: "fine", HoverPrimary: "hover", MaxTouchPoints: 0},
		Hardware: HardwareConfig{Concurrency: 10, DeviceMemoryGB: 8, JSHeapLimitMB: 4096, StorageQuotaMB: 120000},
		WebGL: WebGLConfig{
			Vendor:                 "Google Inc. (Apple)",
			Renderer:               "ANGLE (Apple, ANGLE Metal Renderer: Apple M3, Unspecified Version)",
			Version:                "WebGL 1.0 (OpenGL ES 2.0 Chromium)",
			ShadingLanguageVersion: "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)",
			WebGL1Extensions:       commonWebGL1Exts,
			WebGL2Extensions:       commonWebGL2Exts,
		},
		WebGPU:            WebGPUConfig{Vendor: "apple", Architecture: "common-3", Device: "", Description: "Apple M3"},
		Audio:             AudioConfig{SampleRate: 48000, BaseLatency: 0.00533, OutputLatency: 0.016},
		Fonts:             FontsConfig{Cohort: "stock", Families: []string{"SF Pro Text", "Helvetica Neue", "Helvetica", "Arial", "Menlo", "Monaco", "PingFang SC", "Times New Roman", "Georgia", "Courier New"}},
		MediaDevices:      MediaDevicesConfig{AudioInputs: 1, AudioOutputs: 1, VideoInputs: 1},
		MediaCapabilities: MediaCapabilitiesConfig{Codecs: []CodecSupport{{Codec: "h264", Supported: false, Smooth: false, PowerEfficient: false}, {Codec: "vp8", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "vp9", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "av1", Supported: true, Smooth: true, PowerEfficient: true}}},
		SpeechVoices:      []SpeechVoice{{Name: "Samantha", Lang: "en-US", Default: true, LocalService: true}, {Name: "Alex", Lang: "en-US", LocalService: true}},
		Sensors:           SensorsConfig{BatteryCharging: true, BatteryLevel: 0.94, ConnectionEffectiveType: "4g", KeyboardLayout: "US", PrefersColorScheme: "dark"},
		Widevine:          false,
	},
	{
		SchemaVersion: DocumentSchemaVersion,
		ID:            "macos-x64-chrome",
		Revision:      1,
		Name:          "macOS Intel Radeon (Chrome 150)",
		Provenance:    "preset:macos-x64-chrome@1",
		CapturedAt:    "2026-12-30T00:00:00Z",
		Platform:      "darwin",
		Arch:          "amd64",
		OSVersion:     "15.7.5",
		Browser: func() BrowserConfig {
			brands, full := builtinBrands(150, "150.0.7871.186")
			return BrowserConfig{
				Brand:         "Google Chrome",
				Major:         150,
				FullVersion:   "150.0.7871.186",
				UserAgent:     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
				PlatformToken: "MacIntel",
				UAData:        UADataConfig{Brands: brands, FullVersionList: full, Platform: "macOS", PlatformVersion: "15.7.5", Architecture: "x86", Bitness: "64", Mobile: false},
			}
		}(),
		Screen:   ScreenConfig{Width: 1920, Height: 1080, AvailWidth: 1920, AvailHeight: 1055, DPR: 2, ColorDepth: 24, PointerPrimary: "fine", HoverPrimary: "hover", MaxTouchPoints: 0},
		Hardware: HardwareConfig{Concurrency: 12, DeviceMemoryGB: 8, JSHeapLimitMB: 4096, StorageQuotaMB: 180000},
		WebGL: WebGLConfig{
			Vendor:                 "Google Inc. (AMD)",
			Renderer:               "ANGLE (AMD, ANGLE Metal Renderer: AMD Radeon Pro 5500M, Unspecified Version)",
			Version:                "WebGL 1.0 (OpenGL ES 2.0 Chromium)",
			ShadingLanguageVersion: "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)",
			WebGL1Extensions:       commonWebGL1Exts,
			WebGL2Extensions:       commonWebGL2Exts,
		},
		WebGPU:            WebGPUConfig{Vendor: "amd", Architecture: "rdna-1", Device: "", Description: "AMD Radeon Pro 5500M"},
		Audio:             AudioConfig{SampleRate: 48000, BaseLatency: 0.00533, OutputLatency: 0.018},
		Fonts:             FontsConfig{Cohort: "stock", Families: []string{"SF Pro Text", "Helvetica Neue", "Helvetica", "Arial", "Menlo", "Monaco", "PingFang SC", "Times New Roman", "Georgia", "Courier New"}},
		MediaDevices:      MediaDevicesConfig{AudioInputs: 1, AudioOutputs: 1, VideoInputs: 1},
		MediaCapabilities: MediaCapabilitiesConfig{Codecs: []CodecSupport{{Codec: "h264", Supported: false, Smooth: false, PowerEfficient: false}, {Codec: "vp8", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "vp9", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "av1", Supported: true, Smooth: true, PowerEfficient: false}}},
		SpeechVoices:      []SpeechVoice{{Name: "Samantha", Lang: "en-US", Default: true, LocalService: true}},
		Sensors:           SensorsConfig{BatteryCharging: true, BatteryLevel: 1.0, ConnectionEffectiveType: "4g", KeyboardLayout: "US", PrefersColorScheme: "light"},
		Widevine:          false,
	},
	{
		SchemaVersion: DocumentSchemaVersion,
		ID:            "windows-11-intel-uhd",
		Revision:      1,
		Name:          "Windows 11 Intel UHD 770 (Chrome 150)",
		Provenance:    "preset:windows-11-intel-uhd@1",
		CapturedAt:    "2026-12-30T00:00:00Z",
		Platform:      "windows",
		Arch:          "amd64",
		OSVersion:     "15.0.0",
		Browser: func() BrowserConfig {
			brands, full := builtinBrands(150, "150.0.7871.186")
			return BrowserConfig{
				Brand:         "Google Chrome",
				Major:         150,
				FullVersion:   "150.0.7871.186",
				UserAgent:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
				PlatformToken: "Win32",
				UAData:        UADataConfig{Brands: brands, FullVersionList: full, Platform: "Windows", PlatformVersion: "15.0.0", Architecture: "x86", Bitness: "64", Mobile: false},
			}
		}(),
		Screen:   ScreenConfig{Width: 1920, Height: 1080, AvailWidth: 1920, AvailHeight: 1032, DPR: 1, ColorDepth: 24, PointerPrimary: "fine", HoverPrimary: "hover", MaxTouchPoints: 0},
		Hardware: HardwareConfig{Concurrency: 8, DeviceMemoryGB: 8, JSHeapLimitMB: 4096, StorageQuotaMB: 120000},
		WebGL: WebGLConfig{
			Vendor:                 "Google Inc. (Intel)",
			Renderer:               "ANGLE (Intel, Intel(R) UHD Graphics 770 (0x00004680) Direct3D11 vs_5_0 ps_5_0, D3D11)",
			Version:                "WebGL 1.0 (OpenGL ES 2.0 Chromium)",
			ShadingLanguageVersion: "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)",
			WebGL1Extensions:       commonWebGL1Exts,
			WebGL2Extensions:       commonWebGL2Exts,
		},
		WebGPU:            WebGPUConfig{Vendor: "intel", Architecture: "gen-12lp", Device: "", Description: "Intel(R) UHD Graphics 770"},
		Audio:             AudioConfig{SampleRate: 48000, BaseLatency: 0.01, OutputLatency: 0.025},
		Fonts:             FontsConfig{Cohort: "office", Families: []string{"Segoe UI", "Calibri", "Cambria", "Arial", "Consolas", "Times New Roman", "Verdana", "Tahoma", "Georgia", "Courier New", "Microsoft YaHei"}},
		MediaDevices:      MediaDevicesConfig{AudioInputs: 2, AudioOutputs: 2, VideoInputs: 0},
		MediaCapabilities: MediaCapabilitiesConfig{Codecs: []CodecSupport{{Codec: "h264", Supported: false, Smooth: false, PowerEfficient: false}, {Codec: "vp8", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "vp9", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "av1", Supported: true, Smooth: true, PowerEfficient: false}}},
		SpeechVoices:      []SpeechVoice{{Name: "Microsoft David - English (United States)", Lang: "en-US", Default: true, LocalService: true}, {Name: "Microsoft Zira - English (United States)", Lang: "en-US", LocalService: true}},
		Sensors:           SensorsConfig{BatteryCharging: true, BatteryLevel: 0.87, ConnectionEffectiveType: "4g", KeyboardLayout: "US", PrefersColorScheme: "dark"},
		Widevine:          false,
	},
	{
		SchemaVersion: DocumentSchemaVersion,
		ID:            "windows-11-rtx-desktop",
		Revision:      1,
		Name:          "Windows 11 RTX Desktop (Chrome 150)",
		Provenance:    "preset:windows-11-rtx-desktop@1",
		CapturedAt:    "2026-12-30T00:00:00Z",
		Platform:      "windows",
		Arch:          "amd64",
		OSVersion:     "15.0.0",
		Browser: func() BrowserConfig {
			brands, full := builtinBrands(150, "150.0.7871.186")
			return BrowserConfig{
				Brand:         "Google Chrome",
				Major:         150,
				FullVersion:   "150.0.7871.186",
				UserAgent:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
				PlatformToken: "Win32",
				UAData:        UADataConfig{Brands: brands, FullVersionList: full, Platform: "Windows", PlatformVersion: "15.0.0", Architecture: "x86", Bitness: "64", Mobile: false},
			}
		}(),
		Screen:   ScreenConfig{Width: 2560, Height: 1440, AvailWidth: 2560, AvailHeight: 1392, DPR: 1, ColorDepth: 24, PointerPrimary: "fine", HoverPrimary: "hover", MaxTouchPoints: 0},
		Hardware: HardwareConfig{Concurrency: 16, DeviceMemoryGB: 16, JSHeapLimitMB: 4096, StorageQuotaMB: 250000},
		WebGL: WebGLConfig{
			Vendor:                 "Google Inc. (NVIDIA)",
			Renderer:               "ANGLE (NVIDIA, NVIDIA GeForce RTX 3060 (0x00002504) Direct3D11 vs_5_0 ps_5_0, D3D11)",
			Version:                "WebGL 1.0 (OpenGL ES 2.0 Chromium)",
			ShadingLanguageVersion: "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)",
			WebGL1Extensions:       commonWebGL1Exts,
			WebGL2Extensions:       commonWebGL2Exts,
		},
		WebGPU:            WebGPUConfig{Vendor: "nvidia", Architecture: "ampere", Device: "", Description: "NVIDIA GeForce RTX 3060"},
		Audio:             AudioConfig{SampleRate: 48000, BaseLatency: 0.01, OutputLatency: 0.02},
		Fonts:             FontsConfig{Cohort: "creative", Families: []string{"Segoe UI", "Calibri", "Arial", "Consolas", "Times New Roman", "Verdana", "Tahoma", "Georgia", "Courier New", "Trebuchet MS", "Impact"}},
		MediaDevices:      MediaDevicesConfig{AudioInputs: 2, AudioOutputs: 2, VideoInputs: 1},
		MediaCapabilities: MediaCapabilitiesConfig{Codecs: []CodecSupport{{Codec: "h264", Supported: false, Smooth: false, PowerEfficient: false}, {Codec: "vp8", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "vp9", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "av1", Supported: true, Smooth: true, PowerEfficient: true}}},
		SpeechVoices:      []SpeechVoice{{Name: "Microsoft Mark - English (United States)", Lang: "en-US", Default: true, LocalService: true}},
		Sensors:           SensorsConfig{BatteryCharging: true, BatteryLevel: 1.0, ConnectionEffectiveType: "4g", KeyboardLayout: "US", PrefersColorScheme: "light"},
		Widevine:          false,
	},
	{
		SchemaVersion: DocumentSchemaVersion,
		ID:            "linux-x64-desktop",
		Revision:      1,
		Name:          "Linux x64 Desktop (Chrome 150)",
		Provenance:    "preset:linux-x64-desktop@1",
		CapturedAt:    "2026-12-30T00:00:00Z",
		Platform:      "linux",
		Arch:          "amd64",
		OSVersion:     "6.8.0",
		Browser: func() BrowserConfig {
			brands, full := builtinBrands(150, "150.0.7871.186")
			return BrowserConfig{
				Brand:         "Google Chrome",
				Major:         150,
				FullVersion:   "150.0.7871.186",
				UserAgent:     "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
				PlatformToken: "Linux x86_64",
				UAData:        UADataConfig{Brands: brands, FullVersionList: full, Platform: "Linux", PlatformVersion: "6.8.0", Architecture: "x86", Bitness: "64", Mobile: false},
			}
		}(),
		Screen:   ScreenConfig{Width: 1920, Height: 1080, AvailWidth: 1920, AvailHeight: 1053, DPR: 1, ColorDepth: 24, PointerPrimary: "fine", HoverPrimary: "hover", MaxTouchPoints: 0},
		Hardware: HardwareConfig{Concurrency: 8, DeviceMemoryGB: 8, JSHeapLimitMB: 4096, StorageQuotaMB: 100000},
		WebGL: WebGLConfig{
			Vendor:                 "Google Inc. (Intel)",
			Renderer:               "ANGLE (Intel, Mesa Intel(R) UHD Graphics 630 (CFL GT2), OpenGL 4.6)",
			Version:                "WebGL 1.0 (OpenGL ES 2.0 Chromium)",
			ShadingLanguageVersion: "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)",
			WebGL1Extensions:       commonWebGL1Exts,
			WebGL2Extensions:       commonWebGL2Exts,
		},
		WebGPU:            WebGPUConfig{Vendor: "intel", Architecture: "gen-9", Device: "", Description: "Intel UHD Graphics 630"},
		Audio:             AudioConfig{SampleRate: 48000, BaseLatency: 0.01, OutputLatency: 0.025},
		Fonts:             FontsConfig{Cohort: "stock", Families: []string{"DejaVu Sans", "DejaVu Serif", "DejaVu Sans Mono", "Liberation Sans", "Liberation Serif", "Liberation Mono", "Noto Sans", "Noto Sans CJK SC", "Ubuntu"}},
		MediaDevices:      MediaDevicesConfig{AudioInputs: 1, AudioOutputs: 1, VideoInputs: 0},
		MediaCapabilities: MediaCapabilitiesConfig{Codecs: []CodecSupport{{Codec: "h264", Supported: false, Smooth: false, PowerEfficient: false}, {Codec: "vp8", Supported: true, Smooth: true, PowerEfficient: false}, {Codec: "vp9", Supported: true, Smooth: true, PowerEfficient: false}}},
		SpeechVoices:      []SpeechVoice{},
		Sensors:           SensorsConfig{BatteryCharging: true, BatteryLevel: 1.0, ConnectionEffectiveType: "4g", KeyboardLayout: "US", PrefersColorScheme: "dark"},
		Widevine:          false,
	},
	{
		SchemaVersion: DocumentSchemaVersion,
		ID:            "android-pixel-emulated",
		Revision:      1,
		Name:          "Android Pixel 8 (Emulated Layout · Experimental)",
		Provenance:    "preset:android-pixel-emulated@1",
		CapturedAt:    "2026-12-30T00:00:00Z",
		Platform:      "android",
		Arch:          "arm64",
		OSVersion:     "15.0.0",
		Browser: func() BrowserConfig {
			brands, full := builtinBrands(150, "150.0.7871.186")
			return BrowserConfig{
				Brand:         "Google Chrome",
				Major:         150,
				FullVersion:   "150.0.7871.186",
				UserAgent:     "Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Mobile Safari/537.36",
				PlatformToken: "Linux armv8l",
				UAData:        UADataConfig{Brands: brands, FullVersionList: full, Platform: "Android", PlatformVersion: "15.0.0", Architecture: "", Bitness: "", Model: "Pixel 8", Mobile: true},
			}
		}(),
		Screen:   ScreenConfig{Width: 412, Height: 915, AvailWidth: 412, AvailHeight: 915, DPR: 2.625, ColorDepth: 24, PointerPrimary: "coarse", HoverPrimary: "none", MaxTouchPoints: 5},
		Hardware: HardwareConfig{Concurrency: 8, DeviceMemoryGB: 8, JSHeapLimitMB: 2048, StorageQuotaMB: 40000},
		WebGL: WebGLConfig{
			Vendor:                 "Google Inc. (ARM)",
			Renderer:               "ANGLE (ARM, Immortalis-G715s MC10, OpenGL ES 3.2)",
			Version:                "WebGL 1.0 (OpenGL ES 2.0 Chromium)",
			ShadingLanguageVersion: "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)",
			WebGL1Extensions:       commonWebGL1Exts,
			WebGL2Extensions:       commonWebGL2Exts,
		},
		WebGPU:            WebGPUConfig{Vendor: "arm", Architecture: "valhall", Device: "", Description: "Immortalis-G715s MC10"},
		Audio:             AudioConfig{SampleRate: 48000, BaseLatency: 0.02, OutputLatency: 0.04},
		Fonts:             FontsConfig{Cohort: "stock", Families: []string{"Roboto", "Noto Sans", "Noto Serif", "Noto Sans CJK SC", "Droid Sans Mono"}},
		MediaDevices:      MediaDevicesConfig{AudioInputs: 1, AudioOutputs: 1, VideoInputs: 2},
		MediaCapabilities: MediaCapabilitiesConfig{Codecs: []CodecSupport{{Codec: "h264", Supported: false, Smooth: false, PowerEfficient: false}, {Codec: "vp8", Supported: true, Smooth: true, PowerEfficient: true}, {Codec: "vp9", Supported: true, Smooth: true, PowerEfficient: true}}},
		SpeechVoices:      []SpeechVoice{{Name: "English United States", Lang: "en-US", Default: true, LocalService: true}},
		Sensors:           SensorsConfig{BatteryCharging: false, BatteryLevel: 0.72, ConnectionEffectiveType: "4g", KeyboardLayout: "", PrefersColorScheme: "light"},
		Widevine:          false,
	},
}

func Presets() []PersonaDocument {
	out := make([]PersonaDocument, 0, len(presetCatalog))
	for _, p := range presetCatalog {
		clone := p
		clone.Browser.UAData.Brands = slices.Clone(p.Browser.UAData.Brands)
		clone.Browser.UAData.FullVersionList = slices.Clone(p.Browser.UAData.FullVersionList)
		clone.WebGL.WebGL1Extensions = slices.Clone(p.WebGL.WebGL1Extensions)
		clone.WebGL.WebGL2Extensions = slices.Clone(p.WebGL.WebGL2Extensions)
		clone.Fonts.Families = slices.Clone(p.Fonts.Families)
		clone.MediaCapabilities.Codecs = slices.Clone(p.MediaCapabilities.Codecs)
		clone.SpeechVoices = slices.Clone(p.SpeechVoices)
		if digest, err := clone.CanonicalDigest(); err == nil {
			clone.Digest = digest
		}
		out = append(out, clone)
	}
	return out
}

func LookupPreset(id string) (PersonaDocument, bool) {
	for _, p := range Presets() {
		if p.ID == id {
			return p, true
		}
	}
	return PersonaDocument{}, false
}

func PresetSummaries() []domain.PersonaSummary {
	all := Presets()
	out := make([]domain.PersonaSummary, 0, len(all))
	for _, p := range all {
		out = append(out, Summarize(p, 0))
	}
	return out
}
