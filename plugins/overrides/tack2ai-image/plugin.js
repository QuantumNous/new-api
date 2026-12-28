// Sourcepoint TD catalog, 2026-12-15. Public IDs stay stable across channel mappings.
const BANANA_RATIOS = ["16:9", "1:1", "1:4", "1:8", "21:9", "2:3", "3:2", "3:4", "4:1", "4:3", "4:5", "5:4", "8:1", "9:16"];
// TD prices these pixel sizes in groups. The long edge alone does not determine the price.
const PIXEL_GROUPS = {
  "1K": ["1024x1024", "1024x1280", "1024x1536", "1024x768", "1280x1024", "1536x1024", "1536x512", "1536x768", "1536x864", "1568x672", "512x1536", "672x1568", "768x1024", "768x1536", "864x1536"],
  "2K": ["1024x3072", "1152x2048", "1280x2560", "1344x3136", "1536x2048", "1536x2304", "1792x2240", "2048x1152", "2048x1536", "2048x2048", "2240x1792", "2304x1536", "2560x1280", "3072x1024", "3136x1344"],
  "4K": ["1280x3840", "1632x3808", "1920x3840", "2160x3840", "2304x3456", "2448x3264", "2560x3200", "2880x2880", "3200x2560", "3264x2448", "3456x2304", "3808x1632", "3840x1280", "3840x1920", "3840x2160"],
};
const PIXELS = Object.values(PIXEL_GROUPS).flat();
const MODELS = {
  "gpt-image-2.6-sunburst": { upstream: "gpt-image-2.6-sunburst", maxRefs: 16, maxPrompt: 30000, sizes: PIXELS, qualities: ["high", "low", "max", "medium", "xhigh"], formats: ["png"] },
  "gpt-image-2.6-flare": { upstream: "gpt-image-2.6-flare", maxRefs: 16, maxPrompt: 30000, sizes: PIXELS, qualities: ["high", "low", "max", "medium", "xhigh"], formats: ["png"] },
  "seedream-5.5": { upstream: "seedream-5.5", maxRefs: 8, maxPrompt: 4000, sizes: ["1K", "2K"], ratios: ["16:9", "1:1", "21:9", "2:3", "3:2", "3:4", "4:3", "9:16"] },
  "image2.6-flare-vol": { upstream: "image2.6-flare vol", maxRefs: 16, maxPrompt: 30000, sizes: PIXELS, qualities: ["high", "low", "max", "medium", "xhigh"], formats: ["png"] },
  "image2.6-sunburst-vol": { upstream: "image2.6-sunburst vol", maxRefs: 16, maxPrompt: 30000, sizes: PIXELS, qualities: ["high", "low", "max", "medium", "xhigh"], formats: ["png"] },
  "gpt-image-2.5-flare": { upstream: "image2.5-flare vol", maxRefs: 16, maxPrompt: 30000, maxN: 10, sizes: PIXELS, qualities: ["auto", "high", "low", "max", "medium", "xhigh"], formats: ["jpeg", "png", "webp"] },
  "gpt-image-2.5-sunburst": { upstream: "image2.5-sunburst vol", maxRefs: 16, maxPrompt: 30000, maxN: 10, sizes: PIXELS, qualities: ["auto", "high", "low", "max", "medium", "xhigh"], formats: ["jpeg", "png", "webp"] },
  "seedream-5.5-vol": { upstream: "seedream-5.5 vol", maxRefs: 1, maxPrompt: 30000, sizes: ["16:9", "1:1", "2:3", "3:4", "4:3", "9:16"] },
  "seedream-5.0-pro": { upstream: "seedream-5.0-pro vol", maxRefs: 1, maxPrompt: 30000, sizes: ["16:9", "1:1", "2:3", "3:4", "4:3", "9:16"] },
  "nano-banana-2.1": { upstream: "banana-2.1", maxRefs: 14, maxPrompt: 30000, sizes: ["1K", "2K", "4K"], ratios: BANANA_RATIOS },
  "nano-banana-pro": { upstream: "banana-pro", maxRefs: 3, maxPrompt: 30000, sizes: ["1K", "2K", "4K"], ratios: ["16:9", "1:1", "21:9", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16"] },
  "nano-banana2": { upstream: "banana2", maxRefs: 3, maxPrompt: 30000, sizes: ["1K", "2K", "4K"], ratios: BANANA_RATIOS },
  "muse-image": { upstream: "muse-image", maxRefs: 10, maxPrompt: 4000, ratios: ["16:9", "1:1", "2:3", "3:2", "3:4", "4:3", "9:16"] },
  "doubao-seedream-5-5": { upstream: "doubao-seedream-5-5", maxRefs: 10, maxPrompt: 30000, sizes: ["1K", "2K"], ratios: ["16:9", "1:1", "1:2", "21:9", "2:1", "2:3", "3:2", "3:4", "4:3", "9:16"] },
  "doubao-seedream-5-0-pro": { upstream: "doubao-seedream-5-0-pro", maxRefs: 10, maxPrompt: 30000, sizes: ["1K", "2K"], ratios: ["16:9", "1:1", "21:9", "2:3", "3:2", "3:4", "4:3", "9:16"] },
  "midjourney-v8.2": { upstream: "midjourney-v8.2", maxRefs: 1, maxPrompt: 1024, ratios: ["16:9", "1:1", "21:9", "2:3", "3:2", "3:4", "4:3", "9:16"] },
  "nano-banana-3": { upstream: "nano-banana-3", maxRefs: 14, maxPrompt: 30000, sizes: ["1k", "2k", "4k", "8k"], ratios: BANANA_RATIOS, formats: ["jpeg", "png", "svg", "webp"] },
  "banana-3": { upstream: "banana-3", maxRefs: 14, maxPrompt: 10000, sizes: ["1k", "2k", "4k", "8k"], ratios: BANANA_RATIOS, formats: ["jpeg", "png", "svg", "webp"], optionalPrompt: true },
  "banana-2.1-async": { upstream: "banana-2.1 async", maxRefs: 5, maxPrompt: 10000, sizes: ["1k", "2k", "4k"], ratios: [], optionalPrompt: true },
  "banana-2-async": { upstream: "banana-2 async", maxRefs: 5, maxPrompt: 10000, sizes: ["1k", "2k", "4k"], ratios: [], optionalPrompt: true },
  "banana-pro-async": { upstream: "banana-pro async", maxRefs: 5, maxPrompt: 10000, sizes: ["1k", "2k", "4k"], ratios: [], optionalPrompt: true },
  "midjourney-v9": { upstream: "midjourney-v9", maxRefs: 20, maxPrompt: 30000, ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"] },
  "midjourney-niji-8": { upstream: "midjourney-niji-8", maxRefs: 14, maxPrompt: 1000, ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"] },
};

const IMAGE_TASKS = "/v1/images/tasks";
const BANANA_TASKS = ["nano-banana-3", "banana-3"];
// Canvas encodes the ratio and tier as one OpenAI size. Columns follow
// the model's resolution enum. Ratio-only models use just the first column.
const CANVAS_SIZE_PRESETS = {
  "1:1": ["1024x1024", "2048x2048", "2880x2880", "5760x5760"],
  "16:9": ["1824x1024", "2752x1536", "3840x2160", "7680x4320"],
  "9:16": ["1024x1824", "1536x2752", "2160x3840", "4320x7680"],
  "4:3": ["1360x1024", "2304x1728", "3264x2448", "6528x4896"],
  "3:4": ["1024x1360", "1728x2304", "2448x3264", "4896x6528"],
  "3:2": ["1536x1024", "2496x1664", "3504x2336", "7008x4672"],
  "2:3": ["1024x1536", "1664x2496", "2336x3504", "4672x7008"],
  "2:1": ["1536x768", "2560x1280"],
  "1:2": ["768x1536", "1280x2560"],
  "4:5": ["1024x1280", "1792x2240", "2560x3200", "5120x6400"],
  "5:4": ["1280x1024", "2240x1792", "3200x2560", "6400x5120"],
  "21:9": ["2048x878", "3136x1344", "3808x1632", "7616x3264"],
  "4:1": ["2048x512", "4096x1024", "5760x1440", "11520x2880"],
  "1:4": ["512x2048", "1024x4096", "1440x5760", "2880x11520"],
  "8:1": ["2816x352", "5760x720", "8192x1024", "16384x2048"],
  "1:8": ["352x2816", "720x5760", "1024x8192", "2048x16384"],
};
const DOUBAO_MODELS = ["doubao-seedream-5-5", "doubao-seedream-5-0-pro"];
const SEEDREAM_MODELS = ["seedream-5.5", ...DOUBAO_MODELS];
const BANANA_IMAGES = ["nano-banana-2.1", "nano-banana-pro", "nano-banana2"];
const GPT_IMAGES = ["gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst"];
const SIZED_IMAGES = [...BANANA_IMAGES, ...GPT_IMAGES];
const SEEDREAM_SIZE = { enum: ["1K", "2K"], description: { en: "Output resolution", zh: "输出分辨率" } };
const IMAGE_COUNT = { type: "number", unit: "count", unitLabel: { en: "image", zh: "张" }, description: { en: "Image generation unit price", zh: "图片生成单价" } };
const REQUEST_COUNT = { type: "number", unit: "count", unitLabel: { en: "request", zh: "次" }, description: { en: "Image generation unit price", zh: "图片生成单价" } };
export const meta = {
  apiVersion: 1,
  key: "tack2ai-image",
  name: "Tack2AI Images",
  description: { en: "Tack2AI image generation, editing and asynchronous image tasks", zh: "源点动力图片生成、编辑与异步任务" },
  icon: "text:TD",
  version: "1.1.3",
  author: { name: "Yep" },
  baseUrl: "https://ai.tack2ai.cn",
  models: Object.keys(MODELS),
  fetchMode: "per_task",
  protocols: ["openai_image"],
  routes: [
    { method: "POST", path: IMAGE_TASKS, type: "submit", models: BANANA_TASKS, decode: "imageTask", render: "presentTask" },
    { method: "GET", path: IMAGE_TASKS + "/:task_id", type: "query", render: "presentTask" },
  ],
  usageSchema: { requests: REQUEST_COUNT },
  usageProfiles: [
    {
      models: SIZED_IMAGES,
      schema: {
        image_count: IMAGE_COUNT,
        size: { enum: Object.keys(PIXEL_GROUPS), description: { en: "Output resolution", zh: "输出分辨率" } },
      },
    },
    {
      models: ["seedream-5.5"],
      schema: { image_count: IMAGE_COUNT, size: SEEDREAM_SIZE },
    },
    {
      models: DOUBAO_MODELS,
      schema: {
        image_count: IMAGE_COUNT,
        size: SEEDREAM_SIZE,
        reference_count: { type: "number", unit: "count", unitLabel: { en: "image", zh: "张" }, description: { en: "Reference image unit price", zh: "参考图单价" } },
      },
    },
    {
      models: BANANA_TASKS,
      schema: { image_count: IMAGE_COUNT, size: { enum: ["1k", "2k", "4k", "8k"], description: { en: "Output resolution", zh: "输出分辨率" } } },
    },
  ],
};

function imageSpec(model) {
  if (!Object.prototype.hasOwnProperty.call(MODELS, model)) throw new Error("Unsupported image model");
  return MODELS[model];
}

function readImageRequest(ctx) {
  if (ctx.body?.kind === "json") {
    const body = ctx.body.value;
    if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("A JSON object is required");
    return body;
  }
  if (ctx.body?.kind !== "multipart") throw new Error("Use JSON or multipart form data");
  const body = {};
  for (const [key, items] of Object.entries(ctx.body.fields || {})) {
    if (key === "image" || key === "image[]" || key === "images") {
      body.images = (body.images || []).concat(items);
      continue;
    }
    if (items.length !== 1 || key === "__proto__") throw new Error("Invalid multipart field " + key);
    body[key] = items[0];
  }
  for (const key of ["n", "output_compression", "layer_max_count"]) {
    if (body[key] !== undefined) {
      if (!/^\d+$/.test(body[key])) throw new Error(key + " must be an integer");
      body[key] = Number(body[key]);
    }
  }
  for (const key of ["stream", "layer", "google_search", "image_search", "google_image_search"]) {
    if (body[key] === undefined) continue;
    if (body[key] !== "true" && body[key] !== "false") throw new Error(key + " must be a boolean");
    body[key] = body[key] === "true";
  }
  return body;
}

function imageReferences(req, files, spec) {
  const refs = [];
  for (const value of [req.image, req.images, req["image[]"]]) {
    if (value === undefined) continue;
    for (const item of Array.isArray(value) ? value : [value]) {
      const url = typeof item === "string" ? item.trim() : item?.image_url;
      if (typeof url !== "string" || !/^https?:\/\/[^\s/]+\//i.test(url)) throw new Error("Use a public image URL");
      if (BANANA_TASKS.includes(spec.upstream) && !/^https:\/\//i.test(url)) throw new Error("Banana 3 requires HTTPS image URLs");
      refs.push(url);
    }
  }
  if (refs.length + files.length > spec.maxRefs) throw new Error("Too many reference images for this model");
  if (!files.length) return refs;
  if (BANANA_TASKS.includes(spec.upstream)) throw new Error("Banana 3 requires JSON with public HTTPS image URLs");
  if (refs.length) throw new Error("Send either uploaded files or image URLs");
  let bytes = 0;
  for (const file of files) {
    if (!/^images?(?:\[\d*\])?$/.test(file.field)) throw new Error("Only reference image uploads are supported");
    if (file.size === 0) throw new Error("Reference images must not be empty");
    bytes += file.size;
  }
  if (bytes > 50 * 1024 * 1024) throw new Error("Reference images must total at most 50 MiB");
  return refs;
}

function imageDimensions(body, req, spec) {
  let ratio = req.aspect_ratio ?? req.ratio;
  let size = req.size;
  const ratioInSize = spec.sizes?.[0].includes(":");
  const ratioOnly = ratioInSize || spec.upstream.startsWith("midjourney-") || spec.upstream === "muse-image";
  const usesPresets = ratioOnly || (spec.ratios?.length && spec.sizes?.[0].toUpperCase() === "1K");
  if (usesPresets && typeof size === "string" && size.includes("x")) {
    const ratios = ratioInSize ? spec.sizes : spec.ratios;
    const tiers = ratioOnly ? 1 : spec.sizes.length;
    const presetRatio = ratios.find((key) => CANVAS_SIZE_PRESETS[key].slice(0, tiers).includes(size));
    if (!presetRatio) throw new Error("Unsupported image size");
    if (ratio && ratio !== "auto" && ratio !== presetRatio) throw new Error("Conflicting aspect ratios");
    ratio = presetRatio;
    size = ratioOnly ? undefined : spec.sizes[CANVAS_SIZE_PRESETS[ratio].indexOf(size)];
  }
  if (typeof size === "string" && /^\d+:\d+$/.test(size)) {
    if (ratio && ratio !== size) throw new Error("Conflicting aspect ratios");
    ratio = size;
    size = undefined;
  }
  const resolution = req.resolution ?? req.image_resolution;
  if (resolution !== undefined) {
    if (size && size !== "auto" && String(size).toLowerCase() !== String(resolution).toLowerCase()) throw new Error("Conflicting resolutions");
    size = resolution;
  }
  if (ratioInSize) {
    if (size && size !== "auto") throw new Error("This model expects an aspect ratio in size");
    size = ratio;
    ratio = undefined;
  }
  if (ratio !== undefined && ratio !== "auto") {
    if (!spec.ratios || typeof ratio !== "string" || !/^\d+:\d+$/.test(ratio) || (spec.ratios.length && !spec.ratios.includes(ratio))) {
      throw new Error("Unsupported image aspect ratio");
    }
    body.aspect_ratio = ratio;
  }
  if (spec.sizes === PIXELS) {
    if (size === "auto") throw new Error("Select an explicit pixel size for this model");
    if (size === undefined) size = "1024x1024";
  }
  if (size === undefined || size === "auto") {
    if (spec.sizes?.[0] === "1k" || spec.sizes?.[0] === "1K") body.size = spec.sizes[0];
    return;
  }
  if (typeof size !== "string") throw new Error("Image size must be a string");
  const canonical = spec.sizes?.find((item) => item.toLowerCase() === size.toLowerCase());
  if (!canonical) throw new Error("Unsupported image size");
  body.size = canonical;
}

function bananaTask(body, req, refs) {
  const nano = body.model === "nano-banana-3";
  if (refs.length) body.images = refs;
  const mode = req.generation_type;
  const svg = mode === "svg_layering" || body.output_format === "svg";
  if (mode !== undefined && (!nano || !["svg_layering", "upscale"].includes(mode))) throw new Error("Unsupported generation_type");
  if (req.layer !== undefined && typeof req.layer !== "boolean") throw new Error("layer must be a boolean");
  if (req.layer_max_count !== undefined && !req.layer) throw new Error("layer_max_count requires layer");
  if (mode === "upscale") {
    if (!refs.length || req.layer || svg) throw new Error("Upscaling requires reference images and a raster output");
    if (req.size === undefined && req.resolution === undefined && req.image_resolution === undefined) body.size = "2k";
    if (body.size === "1k") throw new Error("Upscaling requires 2k, 4k or 8k");
    return { model: body.model, generation_type: mode, size: body.size, images: refs, n: 1, output_format: body.output_format || "png" };
  }
  if (req.layer) {
    const layers = req.layer_max_count ?? 4;
    if (!Number.isInteger(layers) || layers < 1 || layers > 6) throw new Error("layer_max_count must be between 1 and 6");
    if (svg || (body.output_format && body.output_format !== "png")) throw new Error("Layer output must be PNG");
    body.layer = true;
    body.layer_max_count = layers;
  }
  if (svg) {
    if (nano && !["1k", "2k"].includes(body.size)) throw new Error("SVG output requires 1k or 2k");
    if (mode) body.generation_type = mode;
    body.output_format = "svg";
    delete body.n;
  }
  const videos = [];
  for (const field of [req.videos, req.video_urls, req.video_url]) {
    if (field !== undefined) videos.push(...(Array.isArray(field) ? field : [field]));
  }
  if (videos.length) {
    if (svg || req.layer || (!nano && refs.length) || videos.length > (nano ? 10 : 1)) throw new Error("Invalid video references");
    if (videos.some((url) => typeof url !== "string" || !/^https?:\/\//i.test(url))) throw new Error("Use public video URLs");
    body.videos = videos;
  }
  if (nano && !svg && !req.layer) {
    for (const field of ["system_instruction", "document_urls", "image_search"]) {
      if (req[field] !== undefined) body[field] = req[field];
    }
  }
  if (nano && req.media_resolution !== undefined) {
    if (!refs.length) throw new Error("media_resolution requires reference images");
    body.media_resolution = req.media_resolution;
  }
  return body;
}

function imageIntent(ctx) {
  const req = readImageRequest(ctx);
  const model = ctx.model || req.model;
  const spec = imageSpec(model);
  const files = ctx.body.files || [];
  const refs = imageReferences(req, files, spec);
  const hasImages = refs.length > 0 || files.length > 0;
  if (ctx.operation === "edit" && !hasImages) throw new Error("Image edits require a reference image");
  if (req.mask !== undefined) throw new Error("Use image references for mask editing");
  if (req.stream !== undefined && req.stream !== false) throw new Error("Streaming image responses are unsupported");
  if (req.response_format !== undefined && !["url", "b64_json"].includes(req.response_format)) throw new Error("Invalid image response format");
  const n = req.n === undefined ? 1 : req.n;
  if (!Number.isInteger(n) || n < 1 || n > (spec.maxN || 1)) throw new Error("Invalid image count for this model");
  if (req.metadata !== undefined || req.parameters !== undefined) throw new Error("Use top-level image parameters");
  const body = { model: spec.upstream, n };
  if (req.prompt !== undefined && typeof req.prompt !== "string") throw new Error("prompt must be text");
  if (req.prompt?.trim()) body.prompt = req.prompt;
  if (body.prompt && Array.from(body.prompt).length > spec.maxPrompt) throw new Error("Prompt exceeds the model limit");
  const task = BANANA_TASKS.includes(model);
  const imageOnly = spec.optionalPrompt || (task && (
    req.generation_type === "upscale" || req.generation_type === "svg_layering" || req.output_format === "svg"
  ));
  if (!body.prompt && !(imageOnly && hasImages) && !(model === "banana-3" && req.videos?.length)) {
    throw new Error("prompt is required");
  }
  imageDimensions(body, req, spec);
  if (req.quality !== undefined && req.quality !== "auto") {
    if (!spec.qualities?.includes(req.quality)) throw new Error("Unsupported quality");
    body.quality = req.quality;
  }
  if (req.output_format !== undefined && !(req.output_format === "png" && !spec.formats)) {
    if (!spec.formats?.includes(req.output_format)) throw new Error("Unsupported output format");
    body.output_format = req.output_format;
  }
  if (spec.upstream.startsWith("image2.5-")) {
    for (const field of ["output_compression", "moderation", "background"]) if (req[field] !== undefined) body[field] = req[field];
  }
  if (model === "midjourney-niji-8") {
    if (req.style !== undefined) body.style = req.style;
    if (req.style_reference_images !== undefined) body.style_reference_images = req.style_reference_images;
  }
  if (["nano-banana-3", "nano-banana-2.1", "nano-banana2"].includes(model)) {
    for (const field of ["thinking_level", "google_search", "google_image_search"]) if (req[field] !== undefined) body[field] = req[field];
  }
  if (task && req.background !== undefined) body.background = req.background;
  if (!task && refs.length) body.image = refs;
  const requestBody = task ? bananaTask(body, req, refs) : body;
  return { kind: "submit", model, action: hasImages ? "image_to_image" : "text_to_image", requestBody };
}

// publicTaskId is allocated once per gateway submission and survives channel retries.
function submitHeaders(ctx) {
  const hash = utils.sha256(ctx.publicTaskId + ":" + (ctx.upstreamModel || ctx.model));
  const key = hash.slice(0, 8) + "-" + hash.slice(8, 12) + "-4" + hash.slice(13, 16) + "-8" + hash.slice(17, 20) + "-" + hash.slice(20, 32);
  return { Authorization: "Bearer " + ctx.apiKey, "Idempotency-Key": key, "Content-Type": "application/json" };
}

function uploadedImageURL(file) {
  let mimeType = (file.mimeType || "").split(";", 1)[0].trim().toLowerCase();
  if (!mimeType || mimeType === "application/octet-stream") {
    const extension = /\.(png|jpe?g|webp|bmp)$/i.exec(file.filename);
    if (extension) mimeType = "image/" + extension[1].toLowerCase();
  }
  if (mimeType === "image/jpg") mimeType = "image/jpeg";
  if (!["image/png", "image/jpeg", "image/webp", "image/bmp"].includes(mimeType)) {
    throw new Error("Upload a PNG, JPEG, WebP or BMP reference image");
  }
  return { __fileRef: file.ref, encoding: "dataUrl", mimeType };
}

export function buildSubmitRequest(ctx) {
  let body = ctx.requestBody;
  const expected = imageSpec(ctx.model).upstream;
  if (body.model !== expected || (ctx.upstreamModel && ctx.upstreamModel !== ctx.model && ctx.upstreamModel !== expected)) throw new Error("Image model mapping mismatch");
  const headers = submitHeaders(ctx);
  const base = ctx.baseUrl.replace(/\/+$/, "");
  if (ctx.files?.length) {
    const image = ctx.files.map(uploadedImageURL);
    if (expected !== "midjourney-v9") {
      const images = image.map((image_url) => ({ image_url }));
      return { method: "POST", url: base + "/openai/v1/images/edits", headers, body: { ...body, images } };
    }
    // MJ V9 declares aspect_ratio only on the native TD edit endpoint.
    body = { ...body, image };
  }
  const tasks = BANANA_TASKS.includes(ctx.model);
  const path = tasks ? IMAGE_TASKS : body.image ? "/v1/images/edits" : "/v1/images/generations";
  if (!tasks) headers["X-TD-Contract"] = "td.image.v1";
  return { method: "POST", url: base + path, body, headers };
}

export function extractUsage(ctx) {
  const body = ctx.requestBody;
  if (BANANA_TASKS.includes(ctx.model)) {
    let count = 1;
    if (body.layer) count = body.layer_max_count;
    else if (body.generation_type === "upscale") count = body.images.length;
    else if (body.model === "nano-banana-3" && body.output_format === "svg") count = 2;
    return { image_count: count, size: body.size };
  }
  if (SEEDREAM_MODELS.includes(ctx.model) || SIZED_IMAGES.includes(ctx.model)) {
    const size = GPT_IMAGES.includes(ctx.model)
      ? Object.keys(PIXEL_GROUPS).find((tier) => PIXEL_GROUPS[tier].includes(body.size))
      : body.size;
    const usage = { image_count: body.n, size };
    if (DOUBAO_MODELS.includes(ctx.model)) {
      // The two reference sources are mutually exclusive. TD waives the first input on 5.0 Pro.
      const inputs = body.image?.length ?? ctx.files?.length ?? 0;
      const free = ctx.model === "doubao-seedream-5-0-pro" ? 1 : 0;
      usage.reference_count = Math.max(0, inputs - free);
    }
    return usage;
  }
  return { requests: 1 };
}

function imagePayloads(body) {
  const result = [];
  const entries = Array.isArray(body?.data) ? body.data : [body?.data];
  for (const entry of entries) {
    const image = {};
    if (typeof entry?.url === "string" && /^https?:\/\/\S+$/i.test(entry.url)) image.url = entry.url;
    if (typeof entry?.b64_json === "string" && entry.b64_json.trim()) image.b64_json = entry.b64_json;
    if (!image.url && !image.b64_json) continue;
    if (typeof entry.revised_prompt === "string") image.revised_prompt = entry.revised_prompt;
    result.push(image);
  }
  if (result.length === 0) {
    for (const url of [body?.preview_url, body?.svg_url]) {
      if (typeof url === "string" && /^https?:\/\/\S+$/i.test(url)) result.push({ url });
    }
  }
  return result;
}

function failureReason(body) {
  return body.fail_reason || body.error?.message || "Image generation failed";
}

const FAILED = ["failed", "cancelled", "canceled", "failure"];
const SUCCEEDED = ["succeeded", "completed", "success"];
const IN_PROGRESS_STATUSES = ["in_progress", "processing", "running", "generating", "archiving", "finalizing", "uploading", "saving", "rendering"];
export function parseSubmitResponse(ctx, response) {
  const body = response.body;
  const status = String(body?.status || "").toLowerCase();
  const id = body?.task_id || body?.id;
  const taskId = typeof id === "string" && id.trim() ? id.trim() : "";
  if (body?.error || FAILED.includes(status)) {
    return { taskId: taskId || ctx.publicTaskId, taskData: {}, immediate: { status: "FAILURE", reason: failureReason(body) } };
  }
  const images = imagePayloads(body);
  if (images.length && (!status || SUCCEEDED.includes(status))) {
    return { taskId: taskId || ctx.publicTaskId, taskData: body, immediate: { status: "SUCCESS", progress: "100%" } };
  }
  if (!taskId) throw new Error("Image submission returned neither an image nor a task ID");
  return { taskId, taskData: { status: status || "queued" } };
}

export function buildQueryRequest(ctx) {
  const id = encodeURIComponent(ctx.taskId);
  let path = BANANA_TASKS.includes(ctx.model) ? IMAGE_TASKS + "/" + id : "/v1/tasks/" + id;
  if (ctx.state?.fetchArtifacts) path = "/v1/tasks/" + id + "/artifacts";
  return { method: "GET", url: ctx.baseUrl.replace(/\/+$/, "") + path, headers: { Authorization: "Bearer " + ctx.apiKey, Accept: "application/json" } };
}

function deliveredImages(body) {
  if (!Array.isArray(body?.artifacts)) return imagePayloads(body);
  return imagePayloads({ data: body.artifacts.filter((item) => item?.type === "image").map((item) => ({ url: item.content_url })) });
}

export function parseTaskResult(ctx, body) {
  if (!body || typeof body !== "object") return { status: "UNKNOWN" };
  const id = body.task_id || body.id;
  if (id && id !== ctx.taskId) return { status: "UNKNOWN", reason: "Image task ID mismatch" };
  const status = String(body.status || "").toLowerCase();
  if (FAILED.includes(status)) return { status: "FAILURE", reason: failureReason(body) };
  if (["pending", "queued", "submitted"].includes(status)) return { status: "QUEUED" };
  if (IN_PROGRESS_STATUSES.includes(status)) {
    const result = { status: "IN_PROGRESS" };
    let progress = Number.NaN;
    if (typeof body.progress === "number") progress = body.progress;
    if (typeof body.progress === "string") {
      const match = /^\s*(\d+(?:\.\d+)?)\s*%?\s*$/.exec(body.progress);
      if (match) progress = Number(match[1]);
    }
    if (Number.isFinite(progress) && progress > 0 && progress < 100) result.progress = progress + "%";
    return result;
  }
  const fetchArtifacts = Boolean(ctx.state?.fetchArtifacts);
  const deliveryStatus = typeof body.delivery_status === "string" ? body.delivery_status.trim().toLowerCase() : "";
  if (!fetchArtifacts && SUCCEEDED.includes(status) && deliveryStatus) {
    if (["failed", "expired"].includes(deliveryStatus)) return { status: "FAILURE", reason: failureReason(body) };
    if (deliveryStatus !== "ready") return { status: "IN_PROGRESS" };
  }
  const mediaState = typeof body.media_delivery?.state === "string" ? body.media_delivery.state.trim().toLowerCase() : "";
  const archiving = fetchArtifacts && Boolean(mediaState) && !["ready", "failed"].includes(mediaState);
  if (fetchArtifacts) {
    if (body.artifacts !== undefined && !Array.isArray(body.artifacts)) return { status: "UNKNOWN", reason: "Missing task artifacts" };
    if (!Array.isArray(body.artifacts) && !archiving) return { status: "UNKNOWN", reason: "Missing task artifacts" };
  } else if (!SUCCEEDED.includes(status)) return { status: "UNKNOWN", reason: "Unrecognized image task status" };
  const images = deliveredImages(body);
  if (!images.length) {
    if (archiving) return { status: "IN_PROGRESS", state: { fetchArtifacts: true } };
    if (!fetchArtifacts && !BANANA_TASKS.includes(ctx.model)) return { status: "IN_PROGRESS", state: { fetchArtifacts: true } };
    return { status: "UNKNOWN", reason: "Image delivery is incomplete" };
  }
  return { status: "SUCCESS", progress: "100%", url: images[0].url || "" };
}

export function extractUsageOnComplete(ctx, result, body) {
  if (result.status !== "SUCCESS") return {};
  if (!BANANA_TASKS.includes(ctx.model) && !SEEDREAM_MODELS.includes(ctx.model) && !SIZED_IMAGES.includes(ctx.model)) return {};
  // An incomplete archive does not establish a lower billable quantity.
  if (body?.media_delivery?.state && body.media_delivery.state !== "ready") return {};
  const images = deliveredImages(body);
  const urls = images.filter((entry) => entry.url).length;
  const encoded = images.filter((entry) => entry.b64_json).length;
  const count = Math.max(urls, encoded);
  const maxCount = BANANA_TASKS.includes(ctx.model) ? (ctx.model === "banana-3" ? 64 : 128) : (MODELS[ctx.model].maxN || 1);
  if (!count || count > maxCount) return {};
  return { image_count: count };
}

export const protocols = {
  openai_image: {
    decodeRequest: imageIntent,
    render(ctx, task) {
      const data = deliveredImages(task.data);
      if (!data.length) throw new Error("Image task has no deliverable output");
      return { data };
    },
  },
};

export const native = {
  imageTask: imageIntent,
  presentTask(ctx, task) {
    const status = { SUCCESS: "succeeded", FAILURE: "failed", IN_PROGRESS: "processing" }[task.status] || "queued";
    const result = { id: task.task_id, task_id: task.task_id, status };
    if (task.progress) result.progress = task.progress;
    if (status === "succeeded") {
      result.data = deliveredImages(task.data);
      if (task.data?.svg_url) result.svg_url = task.data.svg_url;
      if (task.data?.preview_url) result.preview_url = task.data.preview_url;
    }
    if (status === "failed") result.fail_reason = task.fail_reason || "Image generation failed";
    return result;
  },
};
