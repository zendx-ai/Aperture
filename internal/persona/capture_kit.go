package persona

// CaptureKitHTML returns a self-contained zero-dependency HTML page that runs
// locally in any real Chromium browser to export a PersonaDocument JSON file.
func CaptureKitHTML() string {
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>Aperture Persona Capture Kit</title>
<style>
  body{font-family:system-ui,-apple-system,sans-serif;max-width:860px;margin:2rem auto;padding:0 1rem;background:#0e1217;color:#e6edf3;line-height:1.5}
  button{background:#2563eb;color:#fff;border:0;border-radius:6px;padding:.55rem 1rem;font-size:.95rem;cursor:pointer;margin-right:.5rem}
  button:disabled{opacity:.5;cursor:default}
  pre{background:#161b22;border:1px solid #30363d;border-radius:8px;padding:1rem;overflow:auto;max-height:55vh;font-size:.82rem}
  .muted{color:#8b949e}
</style>
</head>
<body>
<h1>Aperture Persona Capture Kit</h1>
<p class="muted">Runs entirely in this browser with zero network uploads. Open this page in the real Chrome install you want to model, click <strong>Capture</strong>, then import the downloaded JSON into Aperture.</p>
<p>
  <button id="capture">Capture browser persona</button>
  <button id="copy" disabled>Copy JSON</button>
  <button id="download" disabled>Download JSON</button>
</p>
<p id="status" class="muted">Ready.</p>
<pre id="out">{}</pre>
<script>
const out = document.getElementById('out');
const statusEl = document.getElementById('status');
const copyBtn = document.getElementById('copy');
const downloadBtn = document.getElementById('download');
let lastJSON = '';
let lastID = 'captured-persona';

function inferOS(plat) {
  const s = String(plat || '').toLowerCase();
  if (s.includes('win')) return 'windows';
  if (s.includes('android')) return 'android';
  if (s.includes('mac')) return 'darwin';
  return 'linux';
}

function inferMajor(ua) {
  const m = String(ua || '').match(/Chrome\/(\d+)/);
  return m ? Number(m[1]) : 0;
}

async function captureWebGL(kind) {
  const c = document.createElement('canvas');
  const gl = c.getContext(kind);
  if (!gl) return null;
  const dbg = gl.getExtension('WEBGL_debug_renderer_info');
  return {
    vendor: dbg ? String(gl.getParameter(dbg.UNMASKED_VENDOR_WEBGL) || '') : String(gl.getParameter(gl.VENDOR) || ''),
    renderer: dbg ? String(gl.getParameter(dbg.UNMASKED_RENDERER_WEBGL) || '') : String(gl.getParameter(gl.RENDERER) || ''),
    version: String(gl.getParameter(gl.VERSION) || ''),
    shadingLanguageVersion: String(gl.getParameter(gl.SHADING_LANGUAGE_VERSION) || ''),
    extensions: gl.getSupportedExtensions() || [],
  };
}

async function captureVoices() {
  const synth = window.speechSynthesis;
  if (!synth) return [];
  let list = synth.getVoices();
  if (!list.length) {
    await new Promise(resolve => {
      const t = setTimeout(resolve, 400);
      synth.addEventListener('voiceschanged', () => { clearTimeout(t); resolve(); }, { once: true });
    });
    list = synth.getVoices();
  }
  return list.slice(0, 64).map(v => ({
    name: v.name, lang: v.lang, default: Boolean(v.default), localService: Boolean(v.localService),
  }));
}

document.getElementById('capture').addEventListener('click', async () => {
  statusEl.textContent = 'Capturing local browser traits...';
  const nav = navigator;
  const uad = nav.userAgentData;
  let high = {};
  if (uad && uad.getHighEntropyValues) {
    try { high = await uad.getHighEntropyValues(['architecture','bitness','model','platformVersion','fullVersionList','wow64','uaFullVersion']); } catch {}
  }
  const major = inferMajor(nav.userAgent);
  const os = inferOS(high.platform || nav.platform);
  const gl1 = await captureWebGL('webgl');
  const gl2 = await captureWebGL('webgl2');
  let webgpu = { vendor: '', architecture: '', device: '', description: '' };
  if (nav.gpu && nav.gpu.requestAdapter) {
    try {
      const adapter = await nav.gpu.requestAdapter();
      const info = adapter && adapter.info ? adapter.info : {};
      webgpu = { vendor: info.vendor || '', architecture: info.architecture || '', device: info.device || '', description: info.description || '' };
    } catch {}
  }
  let audio = { sampleRate: 48000, baseLatency: 0, outputLatency: 0 };
  try {
    const AC = window.AudioContext || window.webkitAudioContext;
    if (AC) {
      const ac = new AC();
      audio = { sampleRate: ac.sampleRate || 48000, baseLatency: ac.baseLatency || 0, outputLatency: ac.outputLatency || 0 };
      await ac.close();
    }
  } catch {}
  let mediaDevices = { audioInputs: 0, audioOutputs: 0, videoInputs: 0 };
  if (nav.mediaDevices && nav.mediaDevices.enumerateDevices) {
    try {
      const devs = await nav.mediaDevices.enumerateDevices();
      for (const d of devs) {
        if (d.kind === 'audioinput') mediaDevices.audioInputs++;
        if (d.kind === 'audiooutput') mediaDevices.audioOutputs++;
        if (d.kind === 'videoinput') mediaDevices.videoInputs++;
      }
    } catch {}
  }
  const speechVoices = await captureVoices();
  let batteryCharging = true, batteryLevel = 1.0;
  if (nav.getBattery) {
    try { const b = await nav.getBattery(); batteryCharging = Boolean(b.charging); batteryLevel = Number(b.level); } catch {}
  }
  const arch = String(high.architecture || '').includes('arm') ? 'arm64' : 'amd64';
  const id = ('capture-' + os + '-' + major + '-' + Math.random().toString(36).slice(2, 8)).toLowerCase();
  lastID = id;
  const doc = {
    schemaVersion: 1,
    id,
    revision: 1,
    name: 'Captured ' + os + ' Chrome ' + major,
    provenance: 'capture',
    capturedAt: new Date().toISOString(),
    platform: os,
    arch,
    osVersion: high.platformVersion || '',
    browser: {
      brand: 'Google Chrome',
      major,
      fullVersion: high.uaFullVersion || '',
      userAgent: nav.userAgent,
      platformToken: nav.platform || '',
      uaData: {
        brands: uad ? uad.brands : [],
        fullVersionList: high.fullVersionList || [],
        platform: high.platform || '',
        platformVersion: high.platformVersion || '',
        architecture: high.architecture || '',
        bitness: high.bitness || '',
        model: high.model || '',
        mobile: Boolean(high.mobile || (uad && uad.mobile)),
        wow64: Boolean(high.wow64),
      },
    },
    screen: {
      width: screen.width, height: screen.height, availWidth: screen.availWidth, availHeight: screen.availHeight,
      dpr: window.devicePixelRatio || 1, colorDepth: screen.colorDepth || 24,
      pointerPrimary: matchMedia('(pointer: fine)').matches ? 'fine' : 'coarse',
      hoverPrimary: matchMedia('(hover: hover)').matches ? 'hover' : 'none',
      maxTouchPoints: nav.maxTouchPoints || 0,
    },
    hardware: {
      concurrency: nav.hardwareConcurrency || 4,
      deviceMemoryGb: nav.deviceMemory || 8,
      jsHeapLimitMb: performance && performance.memory ? Math.round(performance.memory.jsHeapSizeLimit / 1048576) : 4096,
      storageQuotaMb: 0,
    },
    webgl: {
      vendor: gl1 ? gl1.vendor : '', renderer: gl1 ? gl1.renderer : '',
      version: gl1 ? gl1.version : '', shadingLanguageVersion: gl1 ? gl1.shadingLanguageVersion : '',
      webgl1Extensions: gl1 ? gl1.extensions : [], webgl2Extensions: gl2 ? gl2.extensions : [],
    },
    webgpu,
    audio,
    fonts: { cohort: 'captured', families: [] },
    mediaDevices,
    mediaCapabilities: { codecs: [] },
    speechVoices,
    sensors: {
      batteryCharging, batteryLevel,
      connectionEffectiveType: (nav.connection && nav.connection.effectiveType) || '4g',
      keyboardLayout: 'US',
      prefersColorScheme: matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light',
      prefersReducedMotion: matchMedia('(prefers-reduced-motion: reduce)').matches,
    },
    widevine: false,
  };
  lastJSON = JSON.stringify(doc, null, 2);
  out.textContent = lastJSON;
  copyBtn.disabled = false;
  downloadBtn.disabled = false;
  statusEl.textContent = 'Captured locally. Import this JSON into Aperture.';
});

copyBtn.addEventListener('click', async () => {
  await navigator.clipboard.writeText(lastJSON);
  statusEl.textContent = 'Copied to clipboard.';
});

downloadBtn.addEventListener('click', () => {
  const blob = new Blob([lastJSON], { type: 'application/json' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = lastID + '.json';
  a.click();
  URL.revokeObjectURL(a.href);
});
</script>
</body>
</html>
`
}
