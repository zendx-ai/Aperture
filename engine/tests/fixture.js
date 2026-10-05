// Controlled public Canvas and WebGL contracts. No browser objects are patched.
globalThis.runRenderingContract = async function runRenderingContract({
  offscreen = false,
} = {}) {
  const stage = (value) => {
    globalThis.contractStage = value;
    console.debug(
      "[aperture-render-contract]",
      offscreen ? "offscreen" : "html",
      value,
    );
  };
  stage("start");
  const checks = [];
  const check = (name, ok, detail = {}) =>
    checks.push({ name, ok: Boolean(ok), ...detail });
  const bytes = (values) => {
    const data = new Uint8Array(
      values.buffer,
      values.byteOffset,
      values.byteLength,
    );
    let text = "";
    for (let start = 0; start < data.length; start += 8192)
      text += String.fromCharCode(...data.subarray(start, start + 8192));
    return btoa(text);
  };
  const same = (a, b) => a.length === b.length && a.every((v, i) => v === b[i]);
  const digest = (values) => {
    let h = 2166136261;
    for (const value of values) h = Math.imul(h ^ value, 16777619);
    return (h >>> 0).toString(16).padStart(8, "0");
  };
  const makeCanvas = (w, h) => {
    const c = offscreen
      ? new OffscreenCanvas(w, h)
      : document.createElement("canvas");
    c.width = w;
    c.height = h;
    return c;
  };
  const blobURL = async (blob) =>
    "data:image/png;base64," + bytes(new Uint8Array(await blob.arrayBuffer()));
  const exportPNG = async (canvas) => {
    if (canvas instanceof OffscreenCanvas)
      return {
        blob: await blobURL(await canvas.convertToBlob({ type: "image/png" })),
      };
    return {
      dataURL: canvas.toDataURL("image/png"),
      blob: await blobURL(
        await new Promise((resolve) => canvas.toBlob(resolve, "image/png")),
      ),
    };
  };
  const cropBytes = (all, width, x, y, w, h) => {
    const out = [];
    for (let row = 0; row < h; row++)
      out.push(
        ...all.slice(
          ((y + row) * width + x) * 4,
          ((y + row) * width + x + w) * 4,
        ),
      );
    return out;
  };
  const canvas = makeCanvas(95, 63);
  const context = canvas.getContext("2d", { willReadFrequently: true });
  context.fillStyle = "#28486b";
  context.fillRect(0, 0, canvas.width, canvas.height);
  const gradient = context.createLinearGradient(0, 0, 91, 43);
  gradient.addColorStop(0, "#efa442");
  gradient.addColorStop(1, "#348ed2");
  context.fillStyle = gradient;
  context.fillRect(3, 4, 82, 41);
  context.fillStyle = "#153321";
  context.beginPath();
  context.moveTo(6, 52);
  context.bezierCurveTo(15, 30, 59, 62, 88, 48);
  context.lineTo(88, 58);
  context.lineTo(6, 58);
  context.fill();
  context.font = "18px monospace";
  context.fillStyle = "#dcdfed";
  context.fillText("Aperture 123", 4, 30);
  context.font = "12px sans-serif";
  context.fillStyle = "#473119";
  context.fillText("Seed 中文", 9, 45);
  context.font = "24px sans-serif";
  const metrics = ["M", "MMMM", "Aperture render 123", "中文字符"].map(
    (text) => {
      const m = context.measureText(text);
      return {
        text,
        width: m.width,
        left: m.actualBoundingBoxLeft,
        right: m.actualBoundingBoxRight,
        ascent: m.actualBoundingBoxAscent,
        descent: m.actualBoundingBoxDescent,
      };
    },
  );
  check(
    "canvas.text-metrics-positive-and-proportional",
    metrics.every(
      (m) =>
        Number.isFinite(m.width) && m.width > 1 && m.right > 0 && m.ascent > 0,
    ) &&
      metrics[1].width > metrics[0].width * 3.8 &&
      metrics[1].width < metrics[0].width * 4.2,
    { metrics },
  );
  stage("canvas-readback");
  const full = context.getImageData(0, 0, canvas.width, canvas.height).data;
  const repeat = context.getImageData(0, 0, canvas.width, canvas.height).data;
  check("canvas.repeat-stable", same(full, repeat), {
    hashes: [digest(full), digest(repeat)],
  });
  const rectangles = [
    [7, 6, 37, 29],
    [0, 0, 1, 1],
    [94, 62, 1, 1],
    [21, 23, 1, 1],
    [49, 29, 1, 1],
    [4, 10, 87, 40],
  ];
  for (const [x, y, w, h] of rectangles) {
    const actual = context.getImageData(x, y, w, h).data;
    const expected = cropBytes(full, canvas.width, x, y, w, h);
    check(`canvas.crop-${x}-${y}-${w}-${h}`, same(actual, expected), {
      differentBytes: actual.reduce((n, v, i) => n + (v !== expected[i]), 0),
    });
  }
  const transparent = makeCanvas(7, 5);
  const transparentContext = transparent.getContext("2d");
  const supplied = new Uint8ClampedArray(7 * 5 * 4);
  for (let i = 0; i < supplied.length; i += 4) {
    supplied[i] = (i * 7) % 256;
    supplied[i + 1] = (i * 3) % 256;
    supplied[i + 2] = (i * 11) % 256;
    supplied[i + 3] = 255;
  }
  transparentContext.putImageData(new ImageData(supplied, 7, 5), 0, 0);
  const imageRoundTrip = transparentContext.getImageData(0, 0, 7, 5).data;
  check("canvas.putImageData-exact", same(imageRoundTrip, supplied), {
    differentBytes: imageRoundTrip.reduce(
      (n, v, i) => n + (v !== supplied[i]),
      0,
    ),
  });
  stage("canvas-export");
  const exports = await exportPNG(canvas);
  const exportsAgain = await exportPNG(canvas);
  check(
    "canvas.export-repeat-stable",
    JSON.stringify(exports) === JSON.stringify(exportsAgain),
  );
  const glResults = {};
  for (const kind of ["webgl", "webgl2"]) {
    stage(kind + "-start");
    const gc = makeCanvas(19, 11);
    const gl = gc.getContext(kind, {
      preserveDrawingBuffer: true,
      antialias: false,
      alpha: false,
    });
    if (!gl) {
      check(`${kind}.available`, false);
      glResults[kind] = null;
      continue;
    }
    check(`${kind}.available`, true);
    const is2 = kind === "webgl2";
    const vertex = is2
      ? "#version 300 es\nin vec2 position;void main(){gl_Position=vec4(position,0.,1.);}"
      : "attribute vec2 position;void main(){gl_Position=vec4(position,0.,1.);}";
    const fragment =
      (is2 ? "#version 300 es\n" : "") +
      "precision highp float;" +
      (is2 ? "out vec4 outColor;" : "") +
      "void main(){vec2 p=gl_FragCoord.xy;" +
      (is2 ? "outColor" : "gl_FragColor") +
      "=vec4(mod(p.x,7.)/7.,mod(p.y,5.)/5.,0.5+0.25*sin(p.x*p.y),1.);}";
    const compile = (type, source) => {
      const s = gl.createShader(type);
      gl.shaderSource(s, source);
      gl.compileShader(s);
      check(
        `${kind}.${type === gl.VERTEX_SHADER ? "vertex" : "fragment"}-compile`,
        gl.getShaderParameter(s, gl.COMPILE_STATUS),
        { log: gl.getShaderInfoLog(s) },
      );
      return s;
    };
    const program = gl.createProgram();
    gl.attachShader(program, compile(gl.VERTEX_SHADER, vertex));
    gl.attachShader(program, compile(gl.FRAGMENT_SHADER, fragment));
    gl.linkProgram(program);
    check(`${kind}.link`, gl.getProgramParameter(program, gl.LINK_STATUS), {
      log: gl.getProgramInfoLog(program),
    });
    gl.useProgram(program);
    const buffer = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(
      gl.ARRAY_BUFFER,
      new Float32Array([-1, -1, 3, -1, -1, 3]),
      gl.STATIC_DRAW,
    );
    const location = gl.getAttribLocation(program, "position");
    gl.enableVertexAttribArray(location);
    gl.vertexAttribPointer(location, 2, gl.FLOAT, false, 0, 0);
    gl.viewport(0, 0, 19, 11);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
    gl.finish();
    stage(kind + "-readback");
    const all = new Uint8Array(19 * 11 * 4);
    gl.readPixels(0, 0, 19, 11, gl.RGBA, gl.UNSIGNED_BYTE, all);
    check(
      `${kind}.shader-draw-valid`,
      gl.getError() === gl.NO_ERROR &&
        new Set(all.filter((_, i) => i % 4 !== 3)).size > 20 &&
        all.every((v, i) => i % 4 !== 3 || v === 255),
    );
    const again = new Uint8Array(all.length);
    gl.readPixels(0, 0, 19, 11, gl.RGBA, gl.UNSIGNED_BYTE, again);
    check(`${kind}.repeat-stable`, same(all, again));
    for (const [x, y, w, h] of [
      [3, 2, 9, 5],
      [0, 0, 1, 1],
      [18, 10, 1, 1],
      [6, 4, 1, 1],
    ]) {
      const actual = new Uint8Array(w * h * 4);
      gl.readPixels(x, y, w, h, gl.RGBA, gl.UNSIGNED_BYTE, actual);
      const expected = cropBytes(all, 19, x, y, w, h);
      check(
        `${kind}.crop-${x}-${y}-${w}-${h}`,
        gl.getError() === gl.NO_ERROR && same(actual, expected),
        {
          differentBytes: actual.reduce(
            (n, v, i) => n + (v !== expected[i]),
            0,
          ),
        },
      );
    }
    // A 3-pixel RGBA row occupies 12 bytes; PACK_ALIGNMENT=8 gives a 16-byte stride.
    // Both bytes outside the destination view and padding inside it must survive.
    stage(kind + "-pack-alignment");
    gl.pixelStorei(gl.PACK_ALIGNMENT, 8);
    const padded = new Uint8Array(70).fill(177);
    const view = padded.subarray(7, 7 + 52);
    gl.readPixels(2, 3, 3, 3, gl.RGBA, gl.UNSIGNED_BYTE, view);
    const paddedExpected = new Uint8Array(70).fill(177);
    const selected = cropBytes(all, 19, 2, 3, 3, 3);
    for (let row = 0; row < 3; row++)
      paddedExpected.set(
        selected.slice(row * 12, (row + 1) * 12),
        7 + row * 16,
      );
    check(
      `${kind}.pack-alignment-and-view-padding`,
      gl.getError() === gl.NO_ERROR && same(padded, paddedExpected),
      {
        differentBytes: padded.reduce(
          (n, v, i) => n + (v !== paddedExpected[i]),
          0,
        ),
      },
    );
    gl.pixelStorei(gl.PACK_ALIGNMENT, 4);
    if (is2) {
      gl.pixelStorei(gl.PACK_ALIGNMENT, 8);
      gl.pixelStorei(gl.PACK_ROW_LENGTH, 7);
      gl.pixelStorei(gl.PACK_SKIP_ROWS, 2);
      gl.pixelStorei(gl.PACK_SKIP_PIXELS, 1);
      const packed = new Uint8Array(200).fill(190);
      gl.readPixels(1, 1, 3, 3, gl.RGBA, gl.UNSIGNED_BYTE, packed, 5);
      const expected = new Uint8Array(200).fill(190);
      const cropped = cropBytes(all, 19, 1, 1, 3, 3);
      for (let row = 0; row < 3; row++)
        expected.set(
          cropped.slice(row * 12, (row + 1) * 12),
          5 + (2 + row) * 32 + 4,
        );
      check(
        "webgl2.row-length-skip-and-destination-offset",
        gl.getError() === gl.NO_ERROR && same(packed, expected),
        {
          differentBytes: packed.reduce(
            (n, v, i) => n + (v !== expected[i]),
            0,
          ),
        },
      );
      gl.pixelStorei(gl.PACK_ALIGNMENT, 4);
      gl.pixelStorei(gl.PACK_ROW_LENGTH, 0);
      gl.pixelStorei(gl.PACK_SKIP_ROWS, 0);
      gl.pixelStorei(gl.PACK_SKIP_PIXELS, 0);
    }
    stage(kind + "-export");
    const png = await exportPNG(gc);
    const debug = gl.getExtension("WEBGL_debug_renderer_info");
    const identity = {
      vendor: gl.getParameter(gl.VENDOR),
      renderer: gl.getParameter(gl.RENDERER),
      unmaskedVendor: debug && gl.getParameter(debug.UNMASKED_VENDOR_WEBGL),
      unmaskedRenderer: debug && gl.getParameter(debug.UNMASKED_RENDERER_WEBGL),
      maxTextureSize: gl.getParameter(gl.MAX_TEXTURE_SIZE),
      maxRenderbufferSize: gl.getParameter(gl.MAX_RENDERBUFFER_SIZE),
      extensions: gl.getSupportedExtensions(),
    };
    let floatRead = { supported: false };
    const floatExtension = is2
      ? gl.getExtension("EXT_color_buffer_float")
      : gl.getExtension("OES_texture_float") &&
        gl.getExtension("WEBGL_color_buffer_float");
    stage(kind + "-float");
    if (floatExtension) {
      const framebuffer = gl.createFramebuffer();
      const texture = gl.createTexture();
      gl.bindTexture(gl.TEXTURE_2D, texture);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
      gl.texImage2D(
        gl.TEXTURE_2D,
        0,
        is2 ? gl.RGBA32F : gl.RGBA,
        5,
        3,
        0,
        gl.RGBA,
        gl.FLOAT,
        null,
      );
      gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);
      gl.framebufferTexture2D(
        gl.FRAMEBUFFER,
        gl.COLOR_ATTACHMENT0,
        gl.TEXTURE_2D,
        texture,
        0,
      );
      const complete =
        gl.checkFramebufferStatus(gl.FRAMEBUFFER) === gl.FRAMEBUFFER_COMPLETE;
      if (complete) {
        gl.viewport(0, 0, 5, 3);
        gl.drawArrays(gl.TRIANGLES, 0, 3);
        const floats = new Float32Array(5 * 3 * 4);
        gl.readPixels(0, 0, 5, 3, gl.RGBA, gl.FLOAT, floats);
        const error = gl.getError();
        const sub = new Float32Array(2 * 2 * 4);
        gl.readPixels(1, 1, 2, 2, gl.RGBA, gl.FLOAT, sub);
        const subError = gl.getError();
        check(
          `${kind}.float-readback-finite-valid`,
          error === gl.NO_ERROR &&
            floats.every((v) => Number.isFinite(v) && v >= 0 && v <= 1) &&
            floats.every((v, i) => i % 4 !== 3 || v === 1),
          { error },
        );
        check(
          `${kind}.float-crop-coherence`,
          subError === gl.NO_ERROR &&
            same(sub, cropBytes(floats, 5, 1, 1, 2, 2)),
          { error: subError },
        );
        floatRead = {
          supported: true,
          hash: digest(new Uint8Array(floats.buffer)),
        };
      } else {
        floatRead = {
          supported: false,
          reason: "float framebuffer incomplete",
        };
      }
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.deleteTexture(texture);
      gl.deleteFramebuffer(framebuffer);
    }
    glResults[kind] = {
      identity,
      hash: digest(all),
      width: 19,
      height: 11,
      pixels: bytes(all),
      png,
      floatRead,
    };
    const lose = gl.getExtension("WEBGL_lose_context");
    lose?.loseContext();
  }
  stage("complete");
  const transformedText = {};
  const transformedCases = [
    {
      name: "identity",
      matrix: [1, 0, 0, 1, 24, 92],
      font: "48px sans-serif",
      text: "HMW",
    },
    {
      name: "positive-scale",
      matrix: [128, 0, 0, 128, 96, 128],
      font: "1px sans-serif",
      text: "H",
    },
    {
      name: "negative-scale",
      matrix: [-128, 0, 0, 128, 176, 128],
      font: "1px sans-serif",
      text: "H",
    },
    {
      name: "rotated-scale",
      matrix: [
        109.12313775808073, 66.89996530312417, -66.89996530312417,
        109.12313775808073, 80, 128,
      ],
      font: "1px sans-serif",
      text: "H",
    },
    {
      name: "skewed-scale",
      matrix: [96, 36, 72, 128, 80, 128],
      font: "1px sans-serif",
      text: "H",
    },
    {
      name: "anisotropic-scale",
      matrix: [8, 0, 0, 0.5, 32, 96],
      font: "16px sans-serif",
      text: "H",
    },
    {
      name: "max-width",
      matrix: [1, 0, 0, 1, 32, 92],
      font: "48px sans-serif",
      text: "HMW",
      maxWidth: 32,
    },
    {
      name: "scaled-max-width",
      matrix: [128, 0, 0, 128, 96, 128],
      font: "1px sans-serif",
      text: "HMW",
      maxWidth: 0.5,
    },
    {
      name: "singular-scale",
      matrix: [0, 0, 0, 0, 96, 96],
      font: "48px sans-serif",
      text: "H",
    },
    {
      name: "stroke-text",
      matrix: [1.5, 0.2, -0.1, 1.25, 24, 104],
      font: "48px sans-serif",
      text: "HM",
      stroke: true,
    },
  ];
  for (const item of transformedCases) {
    const c = makeCanvas(256, 192);
    const ctx = c.getContext("2d", { willReadFrequently: true });
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, c.width, c.height);
    ctx.setTransform(...item.matrix);
    ctx.font = item.font;
    ctx.fillStyle = "#000";
    ctx.strokeStyle = "#000";
    ctx.lineWidth = 0.5;
    const metrics = ctx.measureText(item.text);
    const before = [
      metrics.width,
      metrics.actualBoundingBoxLeft,
      metrics.actualBoundingBoxRight,
      metrics.actualBoundingBoxAscent,
      metrics.actualBoundingBoxDescent,
    ];
    const method = item.stroke ? "strokeText" : "fillText";
    if (item.maxWidth !== undefined)
      ctx[method](item.text, 0, 0, item.maxWidth);
    else ctx[method](item.text, 0, 0);
    const afterMetric = ctx.measureText(item.text);
    const after = [
      afterMetric.width,
      afterMetric.actualBoundingBoxLeft,
      afterMetric.actualBoundingBoxRight,
      afterMetric.actualBoundingBoxAscent,
      afterMetric.actualBoundingBoxDescent,
    ];
    const image = ctx.getImageData(0, 0, c.width, c.height).data;
    const repeat = ctx.getImageData(0, 0, c.width, c.height).data;
    check("transformed." + item.name + ".repeat-stable", same(image, repeat));
    const subImage = ctx.getImageData(27, 23, 193, 137).data;
    check(
      "transformed." + item.name + ".crop-coherence",
      same(subImage, cropBytes(image, c.width, 27, 23, 193, 137)),
    );
    check(
      "transformed." + item.name + ".metrics-unaffected-by-draw",
      same(before, after),
    );
    let mass = 0,
      xMoment = 0,
      yMoment = 0,
      left = c.width,
      top = c.height,
      right = -1,
      bottom = -1;
    for (let y = 0; y < c.height; y++)
      for (let x = 0; x < c.width; x++) {
        const i = (y * c.width + x) * 4;
        const coverage = (765 - image[i] - image[i + 1] - image[i + 2]) / 765;
        mass += coverage;
        xMoment += (x + 0.5) * coverage;
        yMoment += (y + 0.5) * coverage;
        if (coverage > 0) {
          left = Math.min(left, x);
          top = Math.min(top, y);
          right = Math.max(right, x);
          bottom = Math.max(bottom, y);
        }
      }
    check(
      "transformed." + item.name + ".draws-expected-content",
      item.name === "singular-scale" ? mass === 0 : mass > 1,
    );
    transformedText[item.name] = {
      matrix: item.matrix,
      metrics: before,
      png: await exportPNG(c),
      pixels: bytes(image),
      width: c.width,
      height: c.height,
      hash: digest(image),
      mass,
      centroid: mass ? [xMoment / mass, yMoment / mass] : null,
      bounds: mass ? [left, top, right, bottom] : null,
    };
  }
  const nativeMethods = [];
  const addMethod = (label, method) => {
    const source = Function.prototype.toString.call(method);
    nativeMethods.push({ name: label, native: /\[native code\]/.test(source) });
  };
  addMethod("CanvasRenderingContext2D.getImageData", context.getImageData);
  addMethod("CanvasRenderingContext2D.measureText", context.measureText);
  addMethod("CanvasRenderingContext2D.fillText", context.fillText);
  if (offscreen)
    addMethod("OffscreenCanvas.convertToBlob", canvas.convertToBlob);
  else {
    addMethod("HTMLCanvasElement.toDataURL", canvas.toDataURL);
    addMethod("HTMLCanvasElement.toBlob", canvas.toBlob);
  }
  addMethod(
    "WebGLRenderingContext.readPixels",
    WebGLRenderingContext.prototype.readPixels,
  );
  addMethod(
    "WebGL2RenderingContext.readPixels",
    WebGL2RenderingContext.prototype.readPixels,
  );
  check(
    "public-methods-remain-native",
    nativeMethods.every((x) => x.native),
    { methods: nativeMethods },
  );
  return {
    offscreen,
    checks,
    transformedText,
    canvas: {
      width: canvas.width,
      height: canvas.height,
      hash: digest(full),
      pixels: bytes(full),
      png: exports,
      metrics,
    },
    webgl: glResults,
  };
};
