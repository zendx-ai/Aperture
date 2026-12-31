package browser

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

const (
	challengeProviderBuiltin    = "built-in"
	challengePhaseDetected      = "detected"
	challengePhaseSolving       = "solving"
	challengePhaseSolved        = "solved"
	challengePhaseUnresolved    = "unresolved"
	challengePhaseManual        = "manual_attention"
	challengeMaxFrameActions    = 3
	challengeWindow             = 2 * time.Minute
	challengeMaxWindowActions   = 12
	challengeActionSpacing      = 1200 * time.Millisecond
	challengeSettleAfterAction  = 8 * time.Second
	challengeInspectionTimeout  = 1500 * time.Millisecond
	challengeUnsupportedGrace   = 15 * time.Second
	challengeClickMaxDuration   = 850 * time.Millisecond
	challengeDragMaxDuration    = 1600 * time.Millisecond
	challengeScreenshotTimeout  = 4 * time.Second
	challengeMaxScreenshotBytes = 8 << 20
)

var errChallengeFrameMoved = errors.New("challenge frame changed before input")

// challengeProfile is declarative detection metadata. Adding another
// verification family should require a new data entry, not a new solver path:
// the shared engine discovers the frame, reads its accessible affordances and
// clears it with the same click/drag/settle actions.
type challengeProfile struct {
	Kind                           string
	Label                          string
	FrameHostSuffixes              []string
	FramePathFragments             []string
	RetryPathFragments             []string
	InterstitialTitleParts         []string
	InterstitialURLParts           []string
	PassiveFramePathFragments      []string
	InterstitialResourceParts      []string
	ResponseTokenNames             []string
	ResponseCookieNames            []string
	InlineSelectors                []string
	PreClickSelectors              []string
	PreferClick                    bool
	DisableDrag                    bool
	ClickPointX                    float64
	ClickPointY                    float64
	InlineSuccessSelectors         []string
	InlineSuccessTextParts         []string
	InlineImageBackgroundSelectors []string
	InlineImagePieceSelectors      []string
	InlineImageHandleSelectors     []string
	InlineImageTrackSelectors      []string
}

var builtinChallengeProfiles = []challengeProfile{
	{
		Kind: "turnstile", Label: "Turnstile",
		FrameHostSuffixes:      []string{"challenges.cloudflare.com"},
		FramePathFragments:     []string{"/turnstile/", "/challenge-platform/"},
		RetryPathFragments:     []string{"failure_retry", "crashed_retry"},
		InterstitialTitleParts: []string{"just a moment", "performing security verification"},
		InterstitialURLParts:   []string{"__cf_chl"},
		ResponseTokenNames:     []string{"cf-turnstile-response"},
	},
	{
		Kind: "datadome", Label: "DataDome",
		FrameHostSuffixes:         []string{"captcha-delivery.com"},
		FramePathFragments:        []string{"/captcha/", "/interstitial/", "/blocker/"},
		PassiveFramePathFragments: []string{"/interstitial/"},
	},
	{
		Kind: "vercel", Label: "Vercel",
		InterstitialTitleParts: []string{"vercel security checkpoint", "we're verifying your browser", "failed to verify your browser"},
	},
	{
		Kind: "recaptcha", Label: "reCAPTCHA",
		FrameHostSuffixes:  []string{"google.com", "recaptcha.net"},
		FramePathFragments: []string{"/recaptcha/"},
		ResponseTokenNames: []string{"g-recaptcha-response"},
	},
	{
		Kind: "hcaptcha", Label: "hCaptcha",
		FrameHostSuffixes:  []string{"hcaptcha.com"},
		FramePathFragments: []string{"/captcha/", "/checkbox/"},
		ResponseTokenNames: []string{"h-captcha-response", "g-recaptcha-response"},
	},
	{
		Kind: "awswaf", Label: "AWS WAF",
		FrameHostSuffixes:         []string{"awswaf.com"},
		FramePathFragments:        []string{"/captcha", "/challenge"},
		InterstitialTitleParts:    []string{"verifying connection", "human verification", "aws waf"},
		InterstitialResourceParts: []string{"awswaf.com"},
		ResponseCookieNames:       []string{"aws-waf-token"},
	},
	{
		Kind: "geetest", Label: "GeeTest",
		FrameHostSuffixes:              []string{"geetest.com"},
		FramePathFragments:             []string{"/captcha", "/static/", "/v3/", "/v4/", "/get.php"},
		InlineSelectors:                []string{".geetest_box", ".geetest_panel", ".geetest_popup"},
		InlineSuccessSelectors:         []string{".geetest_lock_success", "[class*=\"geetest_lock_success\"]", ".geetest_success", ".geetest_success_animate", "[class*=\"geetest_success\"]"},
		InlineSuccessTextParts:         []string{"success", "验证成功"},
		InlineImageBackgroundSelectors: []string{".geetest_bg"},
		InlineImagePieceSelectors:      []string{".geetest_slice_bg"},
		InlineImageHandleSelectors:     []string{".geetest_btn"},
		InlineImageTrackSelectors:      []string{".geetest_track"},
	},
	{
		Kind:               "friendlycaptcha",
		Label:              "Friendly Captcha",
		FrameHostSuffixes:  []string{"frcapi.com"},
		FramePathFragments: []string{"/captcha/widget"},
		ResponseTokenNames: []string{"frc-captcha-response"},
		PreferClick:        true,
	},
	{
		Kind:               "mtcaptcha",
		Label:              "MTCaptcha",
		FrameHostSuffixes:  []string{"mtcaptcha.com"},
		FramePathFragments: []string{"/mtcv1/client/iframe"},
		PreferClick:        true,
		DisableDrag:        true,
	},
	{
		Kind:                   "altcha",
		Label:                  "ALTCHA",
		InlineSelectors:        []string{"altcha-widget", ".altcha"},
		InlineSuccessSelectors: []string{".altcha[data-state=\"verified\"]", "altcha-widget[data-state=\"verified\"]"},
	},
	{
		Kind:               "yandex",
		Label:              "Yandex SmartCaptcha",
		FrameHostSuffixes:  []string{"yandex.ru", "yandexcloud.net"},
		FramePathFragments: []string{"/checkbox", "/advanced", "/captcha"},
		InlineSelectors:    []string{".smart-captcha", "[class*=\"smart-captcha\"]"},
		PreClickSelectors:  []string{"#js-button", ".CheckboxCaptcha-Button", "[role=checkbox]"},
		ResponseTokenNames: []string{"smart-token"},
		PreferClick:        true,
		ClickPointX:        0.08,
		ClickPointY:        0.242,
	},
	{
		Kind:               "lemin",
		Label:              "Lemin",
		FrameHostSuffixes:  []string{"leminnow.com"},
		FramePathFragments: []string{"/captcha/", "/widget"},
		InlineSelectors:    []string{"#lemin-cropped-captcha", "[id*=\"lemin\"][id*=\"captcha\"]", ".lemin-captcha"},
	},
	{
		Kind:               "capy",
		Label:              "Capy",
		FrameHostSuffixes:  []string{"capy.me"},
		FramePathFragments: []string{"/puzzle/", "/get_iframe", "/widget"},
		InlineSelectors:    []string{"#capy", ".capy_puzzle", "[id*=\"capy\"][class*=\"puzzle\"]"},
		ResponseTokenNames: []string{"capy-puzzle-answer"},
	},
	{
		Kind:               "yidun",
		Label:              "NetEase Yidun",
		FrameHostSuffixes:  []string{"dun.163.com", "yidun.com", "126.net"},
		FramePathFragments: []string{"/captcha", "/yidun", "/trial/"},
		InlineSelectors:    []string{".yidun_panel", ".yidun_popup", ".yidun_captcha", "[class*=\"yidun\"][class*=\"captcha\"]"},
	},
	{
		Kind:               "captchafox",
		Label:              "CaptchaFox",
		FrameHostSuffixes:  []string{"captchafox.com"},
		FramePathFragments: []string{"/captcha/", "/widget", "/challenge"},
		InlineSelectors:    []string{".captchafox", "[class*=\"captchafox\"]"},
	},
	{
		Kind:               "aliyun",
		Label:              "Alibaba Cloud CAPTCHA",
		FrameHostSuffixes:  []string{"aliyun.com", "alicdn.com"},
		FramePathFragments: []string{"/nocaptcha", "/captcha", "/scaptcha", "/awsc"},
		InlineSelectors:    []string{"#nocaptcha", ".nc_wrapper", ".nc-container", "[id^=\"nc_\"][class*=\"wrapper\"]"},
	},
	{
		Kind:                   "imperva",
		Label:                  "Imperva",
		InterstitialTitleParts: []string{"request unsuccessful", "incapsula incident id"},
	},
	{
		Kind:               "arcaptcha",
		Label:              "ARCaptcha",
		FrameHostSuffixes:  []string{"arcaptcha.co", "arcaptcha.com"},
		FramePathFragments: []string{"/captcha", "/widget", "/challenge"},
		InlineSelectors:    []string{".arcaptcha", "[class*=\"arcaptcha\"]"},
		ResponseTokenNames: []string{"arcaptcha-token"},
		PreferClick:        true,
	},
	{
		Kind:               "atbcaptcha",
		Label:              "atbCAPTCHA",
		FrameHostSuffixes:  []string{"aisecurius.com"},
		FramePathFragments: []string{"/captcha", "/challenge", "/widget"},
		InlineSelectors:    []string{"[class*=\"atb\"][class*=\"captcha\"]", "#atb-captcha"},
		PreferClick:        true,
	},
	{
		Kind:               "cutcaptcha",
		Label:              "CutCaptcha",
		FrameHostSuffixes:  []string{"cutcaptcha.com"},
		FramePathFragments: []string{"/captcha", "/cutcaptcha", "/"},
		ResponseTokenNames: []string{"cap_token"},
	},
	{
		Kind:               "prosopo",
		Label:              "Procaptcha (Prosopo)",
		FrameHostSuffixes:  []string{"prosopo.io"},
		FramePathFragments: []string{"/captcha", "/procaptcha", "/challenge", "/widget", "/js/"},
		InlineSelectors:    []string{".procaptcha", "[class*=\"procaptcha\"]"},
		ResponseTokenNames: []string{"procaptcha-response"},
		PreferClick:        true,
	},
	{
		Kind:               "shumei",
		Label:              "Shumei",
		FrameHostSuffixes:  []string{"fengkongcloud.cn", "fengkongcloud.com", "shumei.com"},
		FramePathFragments: []string{"/ca/", "/captcha", "/verify"},
		InlineSelectors:    []string{".smCaptcha", ".sm-button", ".sm-slider", "[class*=\"smCaptcha\"]"},
		PreferClick:        true,
	},
	{
		Kind:               "vaptcha",
		Label:              "VAPTCHA",
		FrameHostSuffixes:  []string{"vaptcha.com"},
		FramePathFragments: []string{"/captcha", "/v4/", "/v3/", "/challenge", "/widget"},
		InlineSelectors:    []string{"[id*=\"vaptcha\"]", "[class*=\"vaptcha\"]", ".vaptcha"},
		ResponseTokenNames: []string{"vaptcha_token", "vaptcha-token"},
		PreferClick:        true,
	},
	{
		Kind:               "vk",
		Label:              "VK Captcha",
		FrameHostSuffixes:  []string{"id.vk.com", "id.vk.ru"},
		FramePathFragments: []string{"/not_robot_captcha", "/captcha"},
		InlineSelectors:    []string{"#not-robot-captcha-checkbox"},
		PreferClick:        true,
	},
	{
		Kind:                   "cap",
		Label:                  "Cap",
		InlineSelectors:        []string{"cap-widget"},
		InlineSuccessSelectors: []string{"cap-widget[data-state=\"solved\"]", "cap-widget[data-state=\"verified\"]"},
		InlineSuccessTextParts: []string{"verified", "success", "solved"},
		ResponseTokenNames:     []string{"cap-token"},
		PreferClick:            true,
	},
	{
		Kind:                   "amazon",
		Label:                  "Amazon CAPTCHA",
		InterstitialTitleParts: []string{"enter the characters you see below", "sorry, we just need to make sure you're not a robot"},
		InlineSelectors:        []string{"form[action*=\"validateCaptcha\"] img", "form[action*=\"/errors/validateCaptcha\"] img"},
	},
	{
		Kind:            "botdetect",
		Label:           "BotDetect",
		InlineSelectors: []string{"img[src*=\"CaptchaImageHandler.ashx\"]", "img[src*=\"botdetect\"]"},
	},
	{
		Kind:               "tencent",
		Label:              "Tencent Captcha",
		FrameHostSuffixes:  []string{"gtimg.com", "captcha.qq.com"},
		FramePathFragments: []string{"/static/template/", "/tcaptcha/"},
	},
	{
		Kind: "human", Label: "HUMAN",
		FrameHostSuffixes:  []string{"px-cdn.net", "px-cloud.net"},
		FramePathFragments: []string{"/captcha", "/hb/", "/px-captcha"},
		InlineSelectors:    []string{"#px-captcha", "[id*=\"px-captcha\" i]"},
	},
	{
		Kind: "arkose", Label: "Arkose",
		FrameHostSuffixes:  []string{"arkoselabs.com", "funcaptcha.com"},
		FramePathFragments: []string{"/fc/", "/fc2/"},
	},
}

func profileByKind(kind string) (challengeProfile, bool) {
	for _, profile := range builtinChallengeProfiles {
		if profile.Kind == kind {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func pathMatchesAny(path string, fragments []string) bool {
	for _, fragment := range fragments {
		if strings.Contains(path, strings.ToLower(fragment)) {
			return true
		}
	}
	return false
}

func hostMatchesSuffix(host string, suffixes []string) bool {
	for _, suffix := range suffixes {
		suffix = strings.ToLower(suffix)
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (solver *challengeSolver) trustedTestOrigin(origin string) bool {
	return solver.s != nil && solver.s.runtime != nil && solver.s.runtime.challengeTestOrigins[origin]
}

func (solver *challengeSolver) profileForFrameURL(raw string) (challengeProfile, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return challengeProfile{}, false
	}
	host := strings.ToLower(parsed.Hostname())
	origin := strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
	path := strings.ToLower(parsed.Path)
	testOrigin := solver.trustedTestOrigin(origin)
	for _, profile := range builtinChallengeProfiles {
		if !testOrigin && (!strings.EqualFold(parsed.Scheme, "https") || !hostMatchesSuffix(host, profile.FrameHostSuffixes)) {
			continue
		}
		if pathMatchesAny(path, profile.FramePathFragments) {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func (solver *challengeSolver) profileForInterstitial(info *proto.TargetTargetInfo) (challengeProfile, bool) {
	if info == nil {
		return challengeProfile{}, false
	}
	title := strings.ToLower(strings.TrimSpace(info.Title))
	rawURL := strings.ToLower(info.URL)
	for _, profile := range builtinChallengeProfiles {
		if pathMatchesAny(title, profile.InterstitialTitleParts) || pathMatchesAny(rawURL, profile.InterstitialURLParts) {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func profileInterstitial(profile challengeProfile, info *proto.TargetTargetInfo) bool {
	if info == nil {
		return false
	}
	title := strings.ToLower(strings.TrimSpace(info.Title))
	rawURL := strings.ToLower(info.URL)
	return pathMatchesAny(title, profile.InterstitialTitleParts) || pathMatchesAny(rawURL, profile.InterstitialURLParts)
}

func (solver *challengeSolver) pageResourceText(ctx context.Context, p *pageState) string {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return ""
	}
	expression := `function(){return [...document.scripts].map(s=>s.src||"").join("\n").toLowerCase()}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	if err != nil || value == nil {
		return ""
	}
	return value.Value.Str()
}

func (solver *challengeSolver) profileForPageChallenge(ctx context.Context, p *pageState, info *proto.TargetTargetInfo) (challengeProfile, bool) {
	if profile, ok := solver.profileForInterstitial(info); ok {
		return profile, true
	}
	resources := solver.pageResourceText(ctx, p)
	if resources == "" {
		return challengeProfile{}, false
	}
	for _, profile := range builtinChallengeProfiles {
		if pathMatchesAny(resources, profile.InterstitialResourceParts) {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func (solver *challengeSolver) pageMatchesPassiveProfile(ctx context.Context, p *pageState, info *proto.TargetTargetInfo, profile challengeProfile) bool {
	if profileInterstitial(profile, info) {
		return true
	}
	if len(profile.InterstitialResourceParts) == 0 {
		return false
	}
	return pathMatchesAny(solver.pageResourceText(ctx, p), profile.InterstitialResourceParts)
}

func profilePassiveFrame(profile challengeProfile, raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return pathMatchesAny(strings.ToLower(parsed.Path), profile.PassiveFramePathFragments)
}

func isRetryFrame(profile challengeProfile, raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return pathMatchesAny(strings.ToLower(parsed.Path), profile.RetryPathFragments)
}

func candidateKey(candidate challengeFrameCandidate) string {
	return string(candidate.targetID) + "|" + candidate.url
}

func originOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}
