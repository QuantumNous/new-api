// Seedance capabilities from the Ark model list, not prices: the output
// resolutions each model offers, the longest output duration in seconds
// (duration -1 lets Seedance 1.5 pro and 2.x pick a length up to it), whether
// it accepts reference video input (Seedance 2.x prices video-to-video tokens
// separately) and whether audio output is priced separately (Seedance 1.5 pro;
// generate_audio defaults to true). Seedance 1.0 lite is no longer listed and
// keeps the 1.0 pro tiers.
const VIDEO_MODELS = {
  "doubao-seedance-1-0-pro-250528": { resolutions: ["480p", "720p", "1080p"], maxDuration: 12 },
  "doubao-seedance-1-0-lite-t2v": { resolutions: ["480p", "720p", "1080p"], maxDuration: 12 },
  "doubao-seedance-1-0-lite-i2v": { resolutions: ["480p", "720p", "1080p"], maxDuration: 12 },
  "doubao-seedance-1-5-pro-251215": { resolutions: ["480p", "720p", "1080p"], maxDuration: 12, audio: true },
  "doubao-seedance-2-0-260128": { resolutions: ["480p", "720p", "1080p", "4k"], maxDuration: 15, videoInput: true },
  "doubao-seedance-2-0-fast-260128": { resolutions: ["480p", "720p"], maxDuration: 15, videoInput: true },
  "doubao-seedance-2-0-mini-260615": { resolutions: ["480p", "720p"], maxDuration: 15, videoInput: true },
  "doubao-seedance-2-5-260628": { resolutions: ["480p", "720p", "1080p", "4k"], maxDuration: 30, videoInput: true },
  "doubao-seedance-2-5-flash-261115": { resolutions: ["480p", "720p"], minDuration: 4, maxDuration: 30, videoInput: true },
  "doubao-seedance-2-6-261215": { resolutions: ["720p", "1080p", "4k"], minDuration: 4, maxDuration: 30, videoInput: true },
  "doubao-seedance-2-6-flash-261215": { resolutions: ["480p", "720p", "1080p"], minDuration: 4, maxDuration: 30, videoInput: true },
};
// Every Ark resolution tier; an endpoint ID reached through channel mapping
// without a declared profile keeps them all and the longest Seedance duration.
const SEEDANCE_RESOLUTIONS = ["480p", "720p", "1080p", "4k"];
const DEFAULT_VIDEO_PROFILE = { resolutions: SEEDANCE_RESOLUTIONS, maxDuration: 30, videoInput: true };

// Protocol capabilities from the Ark image generation API reference, not prices.
// presets: accepted `size` resolution tiers; minPixels/maxPixels bound `WxH` sizes.
// outputFormat/tools/fastPromptMode mirror the per-model support lists in the API
// reference and were confirmed by live 400s; background marks the models whose
// documented transparency combination rules are enforced locally. rgba marks
// native transparency output (background auto, no transparent input needed);
// layerImages is the ceiling of layer_decomposition_options.max_images and
// replaces MAX_IMAGE_OUTPUTS for the model.
const IMAGE_MODELS = {
  "doubao-seedream-5-5-261028": {
    presets: ["1K", "1.5K", "2K"],
    minPixels: 921600,
    maxPixels: 8294400,
    surchargeAbovePixels: 4630000,
    maxReferenceImages: 10,
    sequential: false,
    layers: true,
    outputFormat: true,
    background: true,
    tools: false,
    fastPromptMode: false,
    rgba: true,
    layerImages: 100,
  },
  "doubao-seedream-5-0-pro-260628": {
    presets: ["1K", "1.5K", "2K"],
    minPixels: 921600,
    maxPixels: 4624220,
    maxReferenceImages: 10,
    sequential: false,
    layers: true,
    outputFormat: true,
    background: true,
    tools: false,
    fastPromptMode: true,
  },
  "doubao-seedream-5-0-flash-260915": {
    presets: ["1K", "1.5K", "2K"],
    minPixels: 921600,
    maxPixels: 4624220,
    maxReferenceImages: 10,
    sequential: false,
    layers: true,
    outputFormat: true,
    background: true,
    tools: false,
    fastPromptMode: false,
  },
  "doubao-seedream-5-0-lite-260128": {
    presets: ["2K", "3K", "4K"],
    minPixels: 3686400,
    maxPixels: 16777216,
    maxReferenceImages: 14,
    sequential: true,
    layers: false,
    outputFormat: true,
    background: false,
    tools: true,
    fastPromptMode: false,
  },
  "doubao-seedream-5-0-260128": {
    presets: ["2K", "3K", "4K"],
    minPixels: 3686400,
    maxPixels: 16777216,
    maxReferenceImages: 14,
    sequential: true,
    layers: false,
    outputFormat: true,
    background: false,
    tools: true,
    fastPromptMode: false,
  },
  "doubao-seedream-4-5-251128": {
    presets: ["2K", "4K"],
    minPixels: 3686400,
    maxPixels: 16777216,
    maxReferenceImages: 14,
    sequential: true,
    layers: false,
    outputFormat: false,
    background: false,
    tools: false,
    fastPromptMode: false,
  },
  "doubao-seedream-4-0-250828": {
    presets: ["1K", "2K", "4K"],
    minPixels: 921600,
    maxPixels: 16777216,
    maxReferenceImages: 14,
    sequential: true,
    layers: false,
    outputFormat: false,
    background: false,
    tools: false,
    fastPromptMode: true,
  },
};
// BytePlus serves the same models under its own names.
const BYTEPLUS_MODELS = {
  "dreamina-seedance-2-0-260128": "doubao-seedance-2-0-260128",
  "dreamina-seedance-2-0-fast-260128": "doubao-seedance-2-0-fast-260128",
  "dreamina-seedance-2-0-mini-260615": "doubao-seedance-2-0-mini-260615",
  "dreamina-seedance-2-5-260628": "doubao-seedance-2-5-260628",
  "dreamina-seedance-2-5-flash-261115": "doubao-seedance-2-5-flash-261115",
  "dreamina-seedance-2-6-261215": "doubao-seedance-2-6-261215",
  "dreamina-seedance-2-6-flash-261215": "doubao-seedance-2-6-flash-261215",
  "dola-seedream-5-0-pro-260628": "doubao-seedream-5-0-pro-260628",
  "dola-seedream-5-5-261028": "doubao-seedream-5-5-261028",
};
for (const name of Object.keys(BYTEPLUS_MODELS)) {
  const models = VIDEO_MODELS[BYTEPLUS_MODELS[name]] ? VIDEO_MODELS : IMAGE_MODELS;
  models[name] = models[BYTEPLUS_MODELS[name]];
}
const IMAGE_RESOLUTIONS = ["1K", "1.5K", "2K", "3K", "4K"];
// Square pixel area of each preset, used only for the submit-time tier estimate.
const IMAGE_PRESET_PIXELS = { "1K": 1048576, "1.5K": 2359296, "2K": 4194304, "3K": 9437184, "4K": 16777216 };
// Endpoint IDs and newer models reach the image route without a profile; accept every documented option.
const DEFAULT_IMAGE_PROFILE = {
  presets: IMAGE_RESOLUTIONS,
  minPixels: 921600,
  maxPixels: 16777216,
  maxReferenceImages: 14,
  sequential: true,
  layers: true,
  outputFormat: true,
  background: true,
  tools: true,
  fastPromptMode: true,
  rgba: true,
  layerImages: 100,
};
const LAYER_SIZE_PRESETS = ["1K", "1.5K", "2K"];
const IMAGE_ACTIONS = ["text_to_image", "image_to_image"];
// Official Seedream pricing boundary: every output image at or below 2.61
// megapixels (1.5K and below) is priced separately from images above it.
const IMAGE_TIER_MAX_PIXELS = 2610000;
// Documented output ceiling: 15 images per group request, or one base image plus 16 layers.
const MAX_IMAGE_OUTPUTS = 17;
// Documented default of layer_decomposition_options.max_images.
const DEFAULT_LAYER_IMAGES = 30;
// Documented reference-image ceiling across Seedream models; bounds usage.input_images.
const MAX_REFERENCE_IMAGES = 14;
// Documented per-image size ceiling for reference images.
const MAX_INPUT_IMAGE_BYTES = 31457280;
// Base64 references must be `data:image/<lowercase format>;base64,<payload>`.
const IMAGE_DATA_URI = /^data:image\/[a-z0-9.+-]+;base64,[A-Za-z0-9+/]+={0,2}$/;
// Responses fields copied verbatim into the Ark body. `background` is excluded:
// on /v1/responses it is the host's boolean background-execution flag, not Ark's
// string transparency option. `tools` is filtered separately.
const IMAGE_REQUEST_KEYS = [
  "size",
  "seed",
  "guidance_scale",
  "response_format",
  "watermark",
  "optimize_prompt",
  "optimize_prompt_options",
  "sequential_image_generation",
  "sequential_image_generation_options",
  "output_format",
  "layer_decomposition",
  "layer_decomposition_options",
];

const IMAGE_UNIT_LABEL = { en: "image", zh: "张", "zh-TW": "張", fr: "image", ja: "枚", ru: "изображение", vi: "ảnh" };
// Each output image is billed at its own pixel tier (official pricing bills
// layers individually). Estimated at submit from the requested size and count;
// settled from data[].size per successful image.
const IMAGE_USAGE_SCHEMA = {
  // Successful output images at or below IMAGE_TIER_MAX_PIXELS.
  images_up_to_1_5k: {
    type: "number",
    unit: "count",
    unitLabel: IMAGE_UNIT_LABEL,
    description: { en: "Image generation unit price (1.5K and below)", zh: "图片生成单价（1.5K 及以下）" },
  },
  // Successful output images above IMAGE_TIER_MAX_PIXELS.
  images_above_1_5k: {
    type: "number",
    unit: "count",
    unitLabel: IMAGE_UNIT_LABEL,
    description: { en: "Image generation unit price (above 1.5K)", zh: "图片生成单价（1.5K 以上）" },
  },
  // A subset of images_above_1_5k. Existing expressions still charge the
  // base rate once. New expressions add only the difference for these images.
  images_above_2k: {
    type: "number",
    unit: "count",
    unitLabel: IMAGE_UNIT_LABEL,
    description: { en: "Image generation surcharge unit price (above 2K)", zh: "图片生成补差单价（2K 以上）" },
  },
  // Reference images: request count at submit, usage.input_images on completion.
  // Seedream 5.0 pro charges from the second image; the expression carries that
  // rule, for example max(u("input_images") - 1, 0) * price.
  input_images: {
    type: "number",
    unit: "count",
    unitLabel: IMAGE_UNIT_LABEL,
    description: { en: "Input image unit price", zh: "输入图片单价" },
  },
  // Layer decomposition outputs (base image plus layers) are priced per layer at their own rate.
  layer_decomposition: {
    type: "boolean",
    description: { en: "Whether layer decomposition is enabled", zh: "是否开启图层拆分" },
  },
};

// Models whose smallest output exceeds IMAGE_TIER_MAX_PIXELS only ever produce
// images above 1.5K, so their pricing has a single output tier.
function hasLowerImageTier(profile) {
  return profile.minPixels <= IMAGE_TIER_MAX_PIXELS;
}

// Usage facts for one Seedream capability profile: the pricing table then
// lists the lower tier and layer decomposition only for models that offer them.
// Remaining fields keep their released keys.
function seedreamUsageSchema(profile) {
  const schema = {};
  if (hasLowerImageTier(profile)) {
    schema.images_up_to_1_5k = IMAGE_USAGE_SCHEMA.images_up_to_1_5k;
    schema.images_above_1_5k = IMAGE_USAGE_SCHEMA.images_above_1_5k;
  } else {
    schema.images_above_1_5k = { ...IMAGE_USAGE_SCHEMA.images_above_1_5k, description: { en: "Image generation unit price", zh: "图片生成单价" } };
  }
  if (profile.surchargeAbovePixels) schema.images_above_2k = IMAGE_USAGE_SCHEMA.images_above_2k;
  schema.input_images = IMAGE_USAGE_SCHEMA.input_images;
  if (profile.layers) schema.layer_decomposition = IMAGE_USAGE_SCHEMA.layer_decomposition;
  return schema;
}

// Image facts always carry all four released keys, so expressions saved
// before the per-model profiles keep their charge.
function seedreamUsageFacts(lower, higher, inputImages, layered) {
  return { images_up_to_1_5k: lower, images_above_1_5k: higher, input_images: inputImages, layer_decomposition: layered };
}

function seedreamUsageExamples(profile) {
  const examples = [{ label: "2K · 1 张", facts: seedreamUsageFacts(0, 1, 0, false) }];
  if (hasLowerImageTier(profile)) examples.push({ label: "1K · 1 张 · 2 张参考图", facts: seedreamUsageFacts(1, 0, 2, false) });
  else examples.push({ label: "2K · 1 张 · 2 张参考图", facts: seedreamUsageFacts(0, 1, 2, false) });
  if (profile.sequential) examples.push({ label: "2K · 4 张组图", facts: seedreamUsageFacts(0, 4, 0, false) });
  if (profile.layers) examples.push({ label: "图层拆分 · 2K 底图 + 4 层 1.5K", facts: seedreamUsageFacts(4, 1, 1, true) });
  if (profile.surchargeAbovePixels) {
    for (const example of examples) example.facts.images_above_2k = 0;
    examples.push({ label: "2880×2880 · 1 张", facts: { ...seedreamUsageFacts(0, 1, 0, false), images_above_2k: 1 } });
  }
  // Examples are complete vectors over the profile schema alone.
  const keys = Object.keys(seedreamUsageSchema(profile));
  return examples.map((example) => ({ label: example.label, facts: Object.fromEntries(keys.map((key) => [key, example.facts[key]])) }));
}

// Usage facts for one Seedance capability profile: the pricing table then
// lists only the resolutions and input kinds the model offers.
function seedanceUsageSchema(profile) {
  const resolutionLabels = {};
  for (const resolution of profile.resolutions) resolutionLabels[resolution] = { en: resolution, zh: resolution };
  const schema = {
    // Upstream billing tokens (estimated at submit, actual on completion).
    tokens: {
      type: "number",
      unit: "token",
      description: { en: "Billing token unit price", zh: "计费 Token 单价" },
    },
    // Output video resolution; Seedance token unit price varies by resolution tier.
    resolution: {
      enum: profile.resolutions,
      enumLabels: resolutionLabels,
      description: { en: "Output video resolution", zh: "输出视频分辨率" },
    },
  };
  // Whether the request includes reference video input; Seedance 2.x prices video-to-video tokens at a lower unit rate.
  if (profile.videoInput) {
    schema.video_input = {
      enum: ["none", "video"],
      enumLabels: { none: { en: "No reference video", zh: "无参考视频" }, video: { en: "With reference video", zh: "有参考视频" } },
      description: { en: "Reference video input", zh: "参考视频输入" },
    };
  }
  // Seedance 1.5 pro prices videos with and without audio differently.
  if (profile.audio) {
    schema.generate_audio = {
      type: "boolean",
      description: { en: "Whether audio is generated", zh: "是否生成音频" },
    };
  }
  return schema;
}

// Display examples for a token-priced profile: 5-second videos at each tier
// from the official Ark formula tokens = (input + output seconds) × W × H ×
// 24 / 1024 with 16:9 max-pixel sizes, cross-checked against Volcengine price
// examples, plus the reference-video and silent variants the profile prices.
function seedanceUsageExamples(profile) {
  const specs = profile.resolutions.map((resolution) => ({
    label: resolution + " · 5s" + (profile.audio ? " · 有声" : ""),
    resolution: resolution,
    seconds: 5,
  }));
  if (profile.videoInput) specs.push({ label: "720p · 5s (+4s 输入视频)", resolution: "720p", seconds: 9, video_input: "video" });
  if (profile.audio) specs.push({ label: "720p · 5s · 无声", resolution: "720p", seconds: 5, generate_audio: false });
  return specs.map((spec) => {
    const facts = { tokens: Math.round(estimateTokens(spec.seconds, spec.resolution)), resolution: spec.resolution };
    if (profile.videoInput) facts.video_input = spec.video_input || "none";
    if (profile.audio) facts.generate_audio = spec.generate_audio !== false;
    return { label: spec.label, facts: facts };
  });
}

// One usage profile per distinct pricing shape of a capability table: models
// whose schema and examples are identical share a profile.
function capabilityUsageProfiles(models, usageSchema, usageExamples) {
  const profiles = [];
  for (const model of Object.keys(models)) {
    const schema = usageSchema(models[model]);
    const examples = usageExamples(models[model]);
    const shape = JSON.stringify([schema, examples]);
    let profile = profiles.find((entry) => entry.shape === shape);
    if (!profile) {
      profile = { shape: shape, models: [], schema: schema, examples: examples };
      profiles.push(profile);
    }
    profile.models.push(model);
  }
  return profiles.map((profile) => ({ models: profile.models, schema: profile.schema, examples: profile.examples }));
}

export const meta = {
  apiVersion: 1,
  key: "doubao",
  name: "Doubao",
  icon: "Doubao.Color",
  description: {
    en: "Volcengine Doubao Seedance video generation and Seedream image generation",
    zh: "火山引擎豆包 Seedance 视频生成与 Seedream 图片生成",
  },
  version: "1.6.1",
  author: { name: "QuantumNous" },
  channelTypes: [54, 45], // VolcEngine-type channels serve Ark video models with the same wire format
  models: Object.keys(VIDEO_MODELS).concat(Object.keys(IMAGE_MODELS)),
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  // Seedream streams its images when asked to (stream: true).
  submitResponseTypes: ["json", "sse"],
  requiredCapabilities: ["duration-auto@1"],
  usageSchema: seedanceUsageSchema(DEFAULT_VIDEO_PROFILE),
  usageExamples: seedanceUsageExamples(DEFAULT_VIDEO_PROFILE),
  usageProfiles: capabilityUsageProfiles(VIDEO_MODELS, seedanceUsageSchema, seedanceUsageExamples).concat(
    capabilityUsageProfiles(IMAGE_MODELS, seedreamUsageSchema, seedreamUsageExamples)
  ),
  // Ark's own paths; the gateway also serves each under /doubao.
  routes: [
    { method: "POST", path: "/api/v3/contents/generations/tasks", type: "submit", decode: "createTask", render: "taskCreated" },
    { method: "GET", path: "/api/v3/contents/generations/tasks/:task_id", type: "query", render: "taskStatus" },
    // The vendor image API answers synchronously and has no task to re-query;
    // the complete response is delivered once and never persisted.
    { method: "POST", path: "/api/v3/images/generations", type: "submit", decode: "createImage", render: "imageCreated", retainResult: false },
  ],
  protocols: [
    { name: "openai_responses", supports: ["stream", "sync", "background"] },
    { name: "openai_video", models: Object.keys(VIDEO_MODELS) },
    { name: "openai_image", models: Object.keys(IMAGE_MODELS) },
  ],
};

function trimmed(value) {
  return String(value || "").trim();
}

// Another New API gateway serves the Ark wire format under /doubao, the form
// every gateway release serves; Ark itself serves the unprefixed paths.
function apiRoot(ctx) {
  return ctx.baseUrl + (ctx.upstream && ctx.upstream.kind === "new_api" ? "/doubao" : "");
}

function objectValue(value, name) {
  if (value === undefined || value === null) return {};
  if (typeof value !== "object" || Array.isArray(value)) throw new Error(name + " must be an object");
  return value;
}

function draftTaskIds(content) {
  const ids = [];
  if (!Array.isArray(content)) return ids;
  for (const item of content) {
    if (!item || typeof item !== "object" || Array.isArray(item)) continue;
    if (item.type !== "draft_task") continue;
    const draft = item.draft_task;
    if (!draft || typeof draft !== "object" || Array.isArray(draft)) continue;
    const id = trimmed(draft.id);
    if (id) ids.push(id);
  }
  return ids;
}

function rewriteDraftTaskContent(content, originTasks) {
  if (!Array.isArray(content)) return content;
  return content.map(function (item) {
    if (!item || typeof item !== "object" || Array.isArray(item) || item.type !== "draft_task") return item;
    const draft = item.draft_task;
    if (!draft || typeof draft !== "object" || Array.isArray(draft) || !trimmed(draft.id)) return item;
    const publicId = trimmed(draft.id);
    let upstream = "";
    if (Array.isArray(originTasks)) {
      for (const task of originTasks) {
        if (task && task.taskId === publicId) {
          upstream = trimmed(task.upstreamTaskId);
          break;
        }
      }
    }
    if (!upstream) throw new Error("origin task is unavailable");
    return Object.assign({}, item, { draft_task: Object.assign({}, draft, { id: upstream }) });
  });
}

function normalizeResolution(value) {
  const raw = trimmed(value).toLowerCase();
  if (SEEDANCE_RESOLUTIONS.includes(raw)) return raw;
  const dims = sizePixels(raw);
  if (!dims) return "";
  // Ark keeps the pixel area of a tier across aspect ratios, including
  // square outputs such as 960x960 (720p) and 2880x2880 (4K).
  if (dims.pixels >= 3840 * 2160) return "4k";
  if (dims.pixels >= 1920 * 1080) return "1080p";
  if (dims.pixels >= 1280 * 720) return "720p";
  return "480p";
}

function hasVideo(content) {
  return Array.isArray(content) && content.some((item) => item && (item.type === "video_url" || Object.prototype.hasOwnProperty.call(item, "video_url")));
}

// Use the same declared model for capabilities and legacy ratios. An Ark
// endpoint ID does not identify a model, so keep the client's declared name.
function declaredVideoModel(ctx) {
  for (const model of [ctx && ctx.upstreamModel, ctx && ctx.model].map(trimmed)) {
    if (Object.prototype.hasOwnProperty.call(VIDEO_MODELS, model)) return model;
  }
  return "";
}

function videoProfile(ctx) {
  return VIDEO_MODELS[declaredVideoModel(ctx)] || DEFAULT_VIDEO_PROFILE;
}

// Read the duration that reaches Ark. Older profiles leave range checks to
// Ark and may specify frames instead. The new profiles default to auto.
function videoDuration(req, profile) {
  const stated = req.vendorBody ? req.vendorBody.duration : req.seconds ?? req.duration ?? req.metadata?.duration;
  if (stated == null) return profile.minDuration ? -1 : 0;
  const seconds = typeof stated === "number" || typeof stated === "string" ? Number(stated) : NaN;
  if (profile.minDuration && seconds !== -1 && (!Number.isInteger(seconds) || seconds < profile.minDuration || seconds > profile.maxDuration))
    throw new Error("duration must be -1 or an integer between " + profile.minDuration + " and " + profile.maxDuration);
  return seconds;
}

// Leave the upstream default unset. Only the token estimate uses a higher
// resolution when the request omits it.
function videoResolution(ctx) {
  const req = ctx.requestBody || {};
  const metadata = req.vendorBody || req.metadata || {};
  const profile = videoProfile(ctx);
  const resolution = normalizeResolution(metadata.resolution || req.size);
  if (!resolution) return "";
  if (!profile.resolutions.includes(resolution))
    throw new Error(trimmed(ctx.upstreamModel || ctx.model) + " resolution must be one of " + profile.resolutions.join(", "));
  return resolution;
}

// Representative 16:9 dimensions per resolution tier for the token estimate.
// Official Ark formula: tokens = seconds × width × height × 24 / 1024.
// Video input duration is omitted; extractUsageOnComplete overlays the real bill.
function resolutionMaxPixels(resolution) {
  if (resolution === "480p") return [854, 480];
  if (resolution === "1080p") return [1920, 1080];
  if (resolution === "4k") return [3840, 2160];
  return [1280, 720];
}

function estimateTokens(seconds, resolution) {
  const dims = resolutionMaxPixels(resolution);
  return (seconds * dims[0] * dims[1] * 24) / 1024;
}

function videoInputRatio(model, resolution, content) {
  model = BYTEPLUS_MODELS[model] || model;
  const video = hasVideo(content);
  const res = trimmed(resolution).toLowerCase();
  if (model === "doubao-seedance-2-6-261215") {
    if (res === "1080p") return video ? 46 / 70 : 77 / 70;
    if (res === "4k") return video ? 19 / 70 : 31 / 70;
    return video ? 42 / 70 : 1;
  }
  // Legacy ratios use Ark's default 720p without video as the base.
  if (model === "doubao-seedance-2-6-flash-261215") {
    if (res === "480p") return video ? 19 / 28 : 31 / 28;
    if (res === "1080p") return video ? 15 / 28 : 25 / 28;
    return video ? 17 / 28 : 1;
  }
  if (model === "doubao-seedance-2-5-260628") {
    if (res === "1080p") return video ? 7.0 / 10.7 : 11.7 / 10.7;
    if (res === "4k") return video ? 19 / 70 : 31 / 70;
    return video ? 42 / 70 : 1;
  }
  if (model === "doubao-seedance-2-0-260128") {
    if (res === "1080p") return video ? 31 / 46 : 51 / 46;
    if (res === "4k") return video ? 16 / 46 : 26 / 46;
    return video ? 28 / 46 : 1;
  }
  if (model === "doubao-seedance-2-5-flash-261115") return video ? 28 / 46 : 1;
  if (model === "doubao-seedance-2-0-fast-260128") return video ? 22 / 37 : 1;
  if (model === "doubao-seedance-2-0-mini-260615") return video ? 14 / 23 : 1;
  return 1;
}

// Channel model mapping may send a declared Seedream model to an Ark endpoint
// ID; the declared name the client sent still describes that endpoint.
function imageModelCandidates(ctx) {
  const req = (ctx && ctx.requestBody) || {};
  return [ctx && ctx.upstreamModel, ctx && ctx.model, req.model].map(trimmed).filter(Boolean);
}

function imageProfile(ctx) {
  for (const model of imageModelCandidates(ctx)) {
    if (Object.prototype.hasOwnProperty.call(IMAGE_MODELS, model)) return IMAGE_MODELS[model];
  }
  return DEFAULT_IMAGE_PROFILE;
}

// Image work is identified by a declared model, or by the decode action for
// endpoint IDs that reach the image route without any declared name.
function imageTask(ctx) {
  return imageModelCandidates(ctx).some((model) => Object.prototype.hasOwnProperty.call(IMAGE_MODELS, model)) || IMAGE_ACTIONS.includes(ctx && ctx.action);
}

function sizePixels(value) {
  const match = /^(\d+)\s*[xX×*]\s*(\d+)$/.exec(trimmed(value));
  if (!match) return null;
  const width = Number(match[1]);
  const height = Number(match[2]);
  if (!Number.isSafeInteger(width) || !Number.isSafeInteger(height) || width <= 0 || height <= 0) return null;
  return { width: width, height: height, pixels: width * height };
}

// Validates the request `size` against the documented per-model presets and
// pixel ranges, normalizes accepted spellings (`2k` -> `2K`, `2048*2048` ->
// `2048x2048`) and returns the pixel area used for the submit-time tier
// estimate. `pixels` is null when the output size is unknown (`auto`), which
// the estimate treats as the higher tier; completion overlays the real sizes.
function imageSize(size, profile, layered) {
  // Documented defaults: 2K / 2048x2048 for image generation, `auto` for layer decomposition.
  if (size === undefined) return { size: undefined, pixels: layered ? null : IMAGE_PRESET_PIXELS["2K"] };
  if (typeof size !== "string") throw new Error("size must be a string");
  const preset = trimmed(size).toUpperCase();
  if (preset === "AUTO") {
    if (!layered) throw new Error("size auto is only supported with layer decomposition");
    return { size: "auto", pixels: null };
  }
  if (IMAGE_RESOLUTIONS.includes(preset)) {
    const allowed = layered ? LAYER_SIZE_PRESETS : profile.presets;
    if (!allowed.includes(preset)) throw new Error("size must be one of " + allowed.join(", ") + (layered ? ", auto" : " or width x height pixels"));
    return { size: preset, pixels: IMAGE_PRESET_PIXELS[preset] };
  }
  if (layered) throw new Error("layer decomposition sizes must be one of " + LAYER_SIZE_PRESETS.join(", ") + ", auto");
  const dims = sizePixels(size);
  if (!dims) throw new Error("size must be a resolution preset or width x height pixels");
  const ratio = dims.width / dims.height;
  if (dims.pixels < profile.minPixels || dims.pixels > profile.maxPixels || ratio < 1 / 16 || ratio > 16)
    throw new Error("size is outside the model's pixel and aspect-ratio limits");
  return { size: dims.width + "x" + dims.height, pixels: dims.pixels };
}

// Builds the upstream /api/v3/images/generations body. Unknown fields pass
// through so the native route mirrors the official API; documented fields are
// type-checked and model capabilities are enforced here, except stream and
// sequential_image_generation, which Ark checks itself. Live probes (2026-09)
// confirmed Ark rejects wrong-typed seed/guidance_scale, output_format on 4.0,
// tools on pro, sequential_image_generation on pro, and non-web_search tools,
// and accepts `optimize_prompt_options: null` as unset.
function convertImage(ctx) {
  const req = ctx.requestBody || {};
  const model = trimmed(ctx.upstreamModel || req.model);
  if (!model) throw new Error("model is required");
  const profile = imageProfile(ctx);
  const body = {};
  for (const key of Object.keys(req)) {
    if (key === "model" || key === "stream" || req[key] === undefined) continue;
    body[key] = req[key];
  }
  body.model = model;
  // Seedream 5.0 lite, 4.5 and 4.0 stream each image as it is generated; Ark
  // answers for the other models.
  if (req.stream !== undefined && typeof req.stream !== "boolean") throw new Error("stream must be a boolean");
  if (req.stream === true) body.stream = true;
  for (const key of ["watermark", "optimize_prompt", "layer_decomposition"]) {
    if (body[key] !== undefined && typeof body[key] !== "boolean") throw new Error(key + " must be a boolean");
  }
  const layered = body.layer_decomposition === true;
  if (layered && !profile.layers) throw new Error("layer_decomposition is not supported by this model");
  if (body.prompt !== undefined && typeof body.prompt !== "string") throw new Error("prompt must be a string");
  if (!layered && !trimmed(body.prompt)) throw new Error("prompt is required");
  const images = body.image === undefined ? [] : Array.isArray(body.image) ? body.image : [body.image];
  for (const image of images) {
    // Multipart uploads stay host file placeholders until submit, when the host
    // inlines them as data:image/<format>;base64 URLs.
    if (image && typeof image === "object" && typeof image.__fileRef === "string" && image.encoding === "dataUrl") continue;
    const value = typeof image === "string" ? trimmed(image) : "";
    if (!/^https?:\/\//i.test(value) && !IMAGE_DATA_URI.test(value))
      throw new Error("image must be an HTTP URL or a data:image/<format>;base64 URL with a lowercase format");
  }
  if (layered && images.length !== 1) throw new Error("layer decomposition requires exactly one input image");
  if (images.length > profile.maxReferenceImages) throw new Error("at most " + profile.maxReferenceImages + " reference images are supported");
  if (body.response_format !== undefined && body.response_format !== "url" && body.response_format !== "b64_json")
    throw new Error("response_format must be url or b64_json");
  if (body.seed !== undefined && !Number.isInteger(body.seed)) throw new Error("seed must be an integer");
  if (body.guidance_scale !== undefined && (typeof body.guidance_scale !== "number" || !Number.isFinite(body.guidance_scale)))
    throw new Error("guidance_scale must be a number");
  if (body.output_format !== undefined) {
    if (body.output_format !== "png" && body.output_format !== "jpeg") throw new Error("output_format must be png or jpeg");
    if (!profile.outputFormat) throw new Error("output_format is not supported by this model");
  }
  // The API reference lists `background` for 5.5, 5.0 pro and flash only, but a live
  // probe showed lite accepting and ignoring it, so other models forward the
  // value and only the listed models' documented combination rules are enforced locally.
  if (body.background !== undefined) {
    if (body.background !== "opaque" && body.background !== "transparent" && !(profile.rgba && body.background === "auto"))
      throw new Error("background must be " + (profile.rgba ? "auto, " : "") + "opaque or transparent");
    if (profile.background && !profile.rgba && body.background === "transparent" && images.length !== 1)
      throw new Error("background transparent requires exactly one input image");
    if (profile.background && body.background === "transparent" && body.output_format === "jpeg")
      throw new Error("background transparent cannot be combined with output_format jpeg");
  }
  if (body.tools !== undefined) {
    if (!Array.isArray(body.tools) || body.tools.some((tool) => !tool || typeof tool !== "object" || Array.isArray(tool) || !trimmed(tool.type)))
      throw new Error("tools must be an array of objects with a string type");
    if (!profile.tools) throw new Error("tools are not supported by this model");
  }
  // JSON null is forwarded as-is: Ark treats it as an unset object (confirmed live).
  const promptOptions = objectValue(body.optimize_prompt_options, "optimize_prompt_options");
  if (promptOptions.mode !== undefined) {
    if (promptOptions.mode !== "standard" && promptOptions.mode !== "fast") throw new Error("optimize_prompt_options.mode must be standard or fast");
    if (promptOptions.mode === "fast" && !profile.fastPromptMode) throw new Error("optimize_prompt_options.mode fast is not supported by this model");
  }
  const sequential = body.sequential_image_generation;
  if (sequential !== undefined && sequential !== "auto" && sequential !== "disabled") throw new Error("sequential_image_generation must be auto or disabled");
  const options = objectValue(body.sequential_image_generation_options, "sequential_image_generation_options");
  let maxImages = 15;
  if (options.max_images !== undefined) {
    if (!Number.isInteger(options.max_images) || options.max_images < 1 || options.max_images > 15)
      throw new Error("max_images must be an integer between 1 and 15");
    maxImages = options.max_images;
  }
  const layerOptions = objectValue(body.layer_decomposition_options, "layer_decomposition_options");
  let layerImages = profile.layerImages ? DEFAULT_LAYER_IMAGES : MAX_IMAGE_OUTPUTS;
  if (profile.layerImages && layerOptions.max_images !== undefined) {
    if (!Number.isInteger(layerOptions.max_images) || layerOptions.max_images < 2 || layerOptions.max_images > profile.layerImages)
      throw new Error("layer_decomposition_options.max_images must be an integer between 2 and " + profile.layerImages);
    layerImages = layerOptions.max_images;
  }
  const size = imageSize(body.size, profile, layered);
  if (size.size !== undefined) body.size = size.size;
  // Submit-time estimate; extractUsageOnComplete overlays the per-image tiers
  // from data[].size and usage.input_images. Auto-sized layers are capped
  // at 2K, so reserve the higher base tier without a surcharge.
  let imageCount = 1;
  if (layered) imageCount = layerImages;
  else if (sequential === "auto") imageCount = Math.max(1, Math.min(maxImages, 15 - images.length)); // reference + generated images ≤ 15
  const higherTier = size.pixels === null || size.pixels > IMAGE_TIER_MAX_PIXELS;
  const facts = seedreamUsageFacts(higherTier ? 0 : imageCount, higherTier ? imageCount : 0, images.length, layered);
  if (profile.surchargeAbovePixels) facts.images_above_2k = size.pixels > profile.surchargeAbovePixels ? imageCount : 0;
  return {
    body: body,
    action: images.length ? "image_to_image" : "text_to_image",
    facts: facts,
  };
}

function imageEntries(body) {
  const data = body && body.data;
  if (Array.isArray(data)) return data.filter((item) => item && typeof item === "object" && !Array.isArray(item));
  return [];
}

function imageURLEntries(body) {
  return imageEntries(body).filter((item) => trimmed(item.url));
}

// The entries of a result that carry an image.
function deliveredImages(body) {
  return imageEntries(body).filter((item) => trimmed(item.url) || trimmed(item.b64_json));
}

// Delivered image payloads of a synchronous result. Payloads are counted,
// never entries: failed group members carry only `error`. A
// usage.generated_images count that is fractional, negative, oversized or
// inconsistent with the delivered payloads means the response is not
// understood; the host then keeps the reservation instead of settling on a guess.
function imagePayloads(body, profile) {
  const maxOutputs = profile.layerImages || MAX_IMAGE_OUTPUTS;
  const payloads = deliveredImages(body);
  if (payloads.length > maxOutputs) throw new Error("too many output images");
  const count = (body.usage || {}).generated_images;
  if (count !== undefined && (!Number.isInteger(count) || count < 0 || count > maxOutputs || count !== payloads.length))
    throw new Error("invalid upstream generated_images");
  return payloads;
}

// Completion facts. Each successful image is counted at its own pixel tier from
// data[].size (official pricing bills layers individually). Payloads without a
// parseable size keep the submit-time tier estimate, except on single-tier
// models where every payload is the upper tier; usage.input_images replaces
// the estimated reference count only when it is a bounded integer.
function imageUsage(body, profile) {
  const usage = body.usage || {};
  const payloads = imagePayloads(body, profile);
  const facts = {};
  if (hasLowerImageTier(profile)) {
    let lower = 0,
      higher = 0,
      above2k = 0,
      sized = true;
    for (const item of payloads) {
      const dims = sizePixels(item.size);
      if (!dims) {
        sized = false;
        break;
      }
      if (dims.pixels > IMAGE_TIER_MAX_PIXELS) higher += 1;
      else lower += 1;
      if (profile.surchargeAbovePixels && dims.pixels > profile.surchargeAbovePixels) above2k += 1;
    }
    if (sized) {
      facts.images_up_to_1_5k = lower;
      facts.images_above_1_5k = higher;
      if (profile.surchargeAbovePixels) facts.images_above_2k = above2k;
    }
  } else {
    facts.images_above_1_5k = payloads.length;
  }
  if (Number.isInteger(usage.input_images) && usage.input_images >= 0 && usage.input_images <= MAX_REFERENCE_IMAGES) facts.input_images = usage.input_images;
  return facts;
}

function responsesInput(req) {
  const texts = [],
    images = [];
  const input = req.input;
  if (typeof input === "string") texts.push(input);
  else if (Array.isArray(input)) {
    for (const item of input) {
      if (typeof item === "string") {
        texts.push(item);
        continue;
      }
      if (!item || typeof item !== "object" || Array.isArray(item)) continue;
      const content = item.content === undefined ? [item] : Array.isArray(item.content) ? item.content : [item.content];
      for (const part of content) {
        if (typeof part === "string") {
          texts.push(part);
          continue;
        }
        if (!part || typeof part !== "object" || Array.isArray(part)) continue;
        if (["input_text", "text"].includes(part.type) && typeof part.text === "string") texts.push(part.text);
        if (["input_image", "image_url"].includes(part.type)) {
          let image = part.image_url;
          if (image && typeof image === "object") image = image.url;
          if (trimmed(image)) images.push(trimmed(image));
        }
      }
    }
  }
  return {
    prompt: texts
      .filter(function (text) {
        return trimmed(text);
      })
      .join("\n"),
    images: images,
  };
}

function responsesVideoText(ctx) {
  const artifact = ctx && ctx.artifacts && ctx.artifacts.video;
  const url = trimmed(artifact && artifact.url);
  if (!url) throw new Error("video artifact is unavailable");
  const escaped = url.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return '<video controls src="' + escaped + '"></video>';
}

function responsesOutputText(ctx, task) {
  const data = artifactData(task);
  if (!imageTask(ctx) && !Array.isArray(data.data)) return responsesVideoText(ctx);
  const parts = [];
  imageURLEntries(data).forEach(function (_, index) {
    const artifact = (ctx.artifacts || {})["image-" + (index + 1)];
    if (!artifact || !trimmed(artifact.url)) throw new Error("image artifact is unavailable");
    parts.push("![Image " + (index + 1) + "](<" + artifact.url + ">)");
  });
  if (!parts.length) throw new Error("image artifact is unavailable");
  return parts.join("\n\n");
}

// Ark's error codes for the statuses the gateway answers with
// (docs.volcengine.com/docs/ark/error-codes).
const ERROR_CODES = {
  400: "InvalidParameter",
  401: "AuthenticationError",
  403: "AccessDenied",
  404: "NotFound",
  408: "RequestTimeout",
  413: "InvalidParameter",
  429: "AccountRateLimitExceeded",
};

export const native = {
  // Ark's own body, sent as is for Ark to check. Ark would call callback_url
  // back with its own task ids, which the gateway does not hand out.
  createTask: function (ctx) {
    if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
    const body = ctx.body.value;
    if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("request body must be an object");
    const model = trimmed(body.model);
    if (!model) throw new Error("model is required");
    if (body.callback_url !== undefined && body.callback_url !== null) throw new Error("callback_url is not supported; query the task instead");
    if (body.content !== undefined && !Array.isArray(body.content)) throw new Error("content must be an array");
    if (!(body.content || []).some((item) => item && typeof item === "object" && !Array.isArray(item))) throw new Error("content is required");
    const hasReference = body.content.some((item) => item && typeof item === "object" && item.type !== "text");
    const intent = { kind: "submit", model: model, action: hasReference ? "image_to_video" : "text_to_video", requestBody: { model: model, vendorBody: body } };
    const originTaskIds = draftTaskIds(body.content);
    if (originTaskIds.length) intent.originTaskIds = originTaskIds;
    return intent;
  },
  taskCreated: function (ctx, task) {
    const data = task.data && typeof task.data === "object" && !Array.isArray(task.data) ? task.data : {};
    return Object.assign({}, data, { id: task.task_id });
  },
  // Ark's last query reply. Before the first poll the task holds the create
  // reply, {id}, which has no status yet; the gateway can fail a task Ark
  // still reports as queued or running (poll failures or the task timeout).
  taskStatus: function (ctx, task) {
    const statusMap = { NOT_START: "queued", SUBMITTED: "queued", QUEUED: "queued", IN_PROGRESS: "running", SUCCESS: "succeeded", FAILURE: "failed" };
    const data = task.data && typeof task.data === "object" && !Array.isArray(task.data) ? task.data : {};
    const output = Object.assign({}, data, { id: task.task_id });
    if (typeof output.status !== "string") output.status = statusMap[task.status] || "queued";
    if (task.status === "FAILURE" && (output.status === "queued" || output.status === "running")) {
      output.status = "failed";
      output.error = { code: "InternalServiceError", message: task.fail_reason || "task failed" };
    }
    return output;
  },
  // Seedream's own body: Base64 images and streamed images come back as Ark
  // sends them.
  createImage: function (ctx) {
    if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
    const body = ctx.body.value;
    if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("request body must be an object");
    const model = trimmed(body.model);
    if (!model) throw new Error("model is required");
    const requestBody = Object.assign({}, body, { model: model });
    const converted = convertImage({ model: model, requestBody: requestBody });
    return { kind: "submit", model: model, action: converted.action, requestBody: requestBody };
  },
  imageCreated: function (ctx, task) {
    return task.data && typeof task.data === "object" && !Array.isArray(task.data) ? task.data : {};
  },
  error: function (ctx, error) {
    return { error: { code: ERROR_CODES[error.httpStatus] || "InternalServiceError", message: error.message } };
  },
};

export function buildSubmitRequest(ctx) {
  if (imageTask(ctx)) {
    const converted = convertImage(ctx);
    const streaming = converted.body.stream === true;
    return {
      url: apiRoot(ctx) + "/api/v3/images/generations",
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: streaming ? "text/event-stream" : "application/json", Authorization: "Bearer " + ctx.apiKey },
      body: converted.body,
      action: converted.action,
      rewriteModel: converted.body.model,
      responseType: streaming ? "sse" : "json",
    };
  }
  const req = ctx.requestBody;
  const resolution = videoResolution(ctx);
  const seconds = videoDuration(req, videoProfile(ctx));
  if (req.vendorBody) {
    const sent = Object.assign({}, req.vendorBody, { model: ctx.upstreamModel || req.vendorBody.model });
    sent.content = rewriteDraftTaskContent(sent.content, ctx.originTasks);
    return {
      url: apiRoot(ctx) + "/api/v3/contents/generations/tasks",
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
      body: sent,
      action: sent.content.some((item) => item && typeof item === "object" && item.type !== "text") ? "image_to_video" : "text_to_video",
      rewriteModel: sent.model,
    };
  }
  // The host protocols map the prompt, images and seconds onto Ark's fields.
  const metadata = req.metadata || {};
  const body = Object.assign({ model: req.model || "", content: [] }, metadata);
  const imageContent = [];
  const images = Array.isArray(req.images) ? req.images : [];
  for (const url of images) imageContent.push({ type: "image_url", image_url: { url: url } });
  const metadataContent = Array.isArray(body.content) ? body.content : [];
  body.content = imageContent.concat(metadataContent).filter((item) => item && item.type !== "text");
  // Explicit media and draft tasks take precedence over a single frame URL.
  const reference = req.input_reference ?? req.image;
  if (!body.content.length && reference != null) {
    if (typeof reference !== "string" || !reference.trim()) throw new Error("input_reference or image must be a non-empty string");
    body.content.push({ type: "image_url", image_url: { url: reference.trim() }, role: "first_frame" });
  }
  const hasReference = body.content.length > 0;
  if (trimmed(req.prompt) || !hasReference) body.content.push({ type: "text", text: req.prompt || "" });
  if (Array.isArray(body.content)) body.content = rewriteDraftTaskContent(body.content, ctx.originTasks);
  // -1 lets the model pick the length; extractUsage reserves the longest one.
  if ((req.seconds != null || req.duration != null) && (seconds > 0 || seconds === -1)) body.duration = Math.trunc(seconds);
  if (!body.resolution && resolution) body.resolution = resolution;
  body.model = ctx.upstreamModel || body.model;
  return {
    url: apiRoot(ctx) + "/api/v3/contents/generations/tasks",
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
    body: body,
    action: hasReference ? "image_to_video" : "text_to_video",
    rewriteModel: body.model,
  };
}

// Ark's image stream (docs.volcengine.com/docs/ark/image-generation-streaming-responses):
// image_generation.partial_succeeded for each image, partial_failed for each
// image that failed, completed with the usage, a bare error for a request that
// failed as a whole, and [DONE]. The client receives every event as Ark sent
// it; the state keeps what settles the request, a Base64 image as a marker
// standing for the payload the client already has.
export function parseSubmitEvent(ctx, event, previousState) {
  const state = previousState ? utils.json.clone(previousState) : { data: [] };
  if (trimmed(event.data) === "[DONE]") return { state: state, done: true };
  const body = JSON.parse(event.data);
  if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("invalid image stream event");
  if (body.type === "image_generation.partial_succeeded") {
    const image = { image_index: body.image_index, size: body.size };
    if (trimmed(body.url)) image.url = body.url;
    else if (trimmed(body.b64_json)) image.b64_json = "streamed";
    state.data.push(image);
  } else if (body.type === "image_generation.partial_failed") {
    state.data.push({ image_index: body.image_index, error: body.error });
  } else if (body.type === "image_generation.completed") {
    state.model = body.model;
    state.created = body.created;
    if (body.usage) state.usage = body.usage;
  } else if (body.error) {
    state.error = body.error;
  }
  return { state: state, done: false };
}

export function parseSubmitResponse(ctx, resp) {
  if (imageTask(ctx)) {
    const body = resp.body;
    if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("invalid image generation response");
    const payloads = deliveredImages(body);
    // The synchronous API has no vendor task; keep the host-issued public id.
    const taskId = trimmed(ctx.publicTaskId);
    if (!payloads.length) {
      const failure =
        body.error && typeof body.error === "object"
          ? (trimmed(body.error.code) || "upstream_error") + ": " + (trimmed(body.error.message) || "image generation failed")
          : "image generation returned no images";
      // A streamed request's events have reached the client, where a thrown
      // error keeps the reservation. Ark's error event, or its completion
      // event without an image, says nothing billable was made.
      if (taskId && (ctx.requestBody || {}).stream === true && (body.error || body.usage))
        return { taskId: taskId, taskData: body, immediate: { status: "FAILURE", reason: failure } };
      throw new Error(failure);
    }
    if (!taskId) throw new Error("missing gateway task id");
    const url = payloads.find((item) => trimmed(item.url));
    return { taskId: taskId, taskData: body, immediate: { status: "SUCCESS", progress: "100%", url: url ? trimmed(url.url) : "" } };
  }
  if (!resp.body || !resp.body.id) throw new Error("task_id is empty");
  return { taskId: resp.body.id, taskData: resp.body };
}

export function extractUsage(ctx) {
  if (imageTask(ctx)) {
    const facts = convertImage(ctx).facts;
    // Legacy per-call pricing multiplies the price by every ratio returned
    // here, so the reservation ratio is the total requested output count
    // alone; task expressions read the tiered facts and the reference count.
    if (ctx.usagePurpose === "billing_ratios") return { image_count: facts.images_up_to_1_5k + facts.images_above_1_5k };
    return facts;
  }
  const req = ctx.requestBody || {};
  const metadata = req.vendorBody || req.metadata || {};
  const requestedResolution = videoResolution(ctx);
  if (ctx.usagePurpose === "billing_ratios") {
    const ratio = videoInputRatio(declaredVideoModel(ctx), requestedResolution, metadata.content);
    return ratio === 1 ? null : { video_input_ratio: ratio };
  }
  const profile = videoProfile(ctx);
  // Automatic duration reserves the longest video the model can produce.
  let seconds = videoDuration(req, profile);
  if (seconds === -1) seconds = profile.maxDuration;
  if (!Number.isFinite(seconds) || seconds <= 0) {
    const frames = Number(metadata.frames);
    seconds = Number.isFinite(frames) && frames > 0 ? Math.floor(frames / 24) : profile.maxDuration;
  }
  if (seconds <= 0) seconds = 5;
  seconds = Math.min(seconds, 3600);
  const resolution = requestedResolution || (profile.resolutions.includes("1080p") ? "1080p" : profile.resolutions[profile.resolutions.length - 1]);
  const facts = { tokens: estimateTokens(seconds, resolution), resolution: resolution };
  // Every model reports video_input, including those whose profile omits it:
  // expressions saved when all Seedance models declared the field then keep
  // matching their no-video tier.
  facts.video_input = hasVideo(metadata.content) ? "video" : "none";
  if (profile.audio) facts.generate_audio = metadata.generate_audio !== false;
  return facts;
}

export function extractUsageOnSubmit(ctx, body) {
  // Only legacy per-call pricing calls this hook, and the host multiplies the
  // price by every ratio it returns, so a synchronous image result settles on
  // the delivered output count alone. Task expressions settle the tiered
  // facts through extractUsageOnComplete instead.
  if (!imageTask(ctx)) return null;
  const count = imagePayloads(body || {}, imageProfile(ctx)).length;
  return count ? { image_count: count } : {};
}

export function buildQueryRequest(ctx) {
  return {
    url: apiRoot(ctx) + "/api/v3/contents/generations/tasks/" + ctx.taskId,
    method: "GET",
    headers: { Accept: "application/json", "Content-Type": "application/json", Authorization: "Bearer " + ctx.apiKey },
  };
}

export function parseTaskResult(ctx, body) {
  if (!trimmed(ctx.taskId) || !body || body.id !== ctx.taskId) throw new Error("upstream task ID mismatch");
  if (body.status === "queued") return { status: "QUEUED", progress: "10%" };
  if (body.status === "running") return { status: "IN_PROGRESS", progress: "50%" };
  if (body.status === "succeeded") {
    const result = { status: "SUCCESS", progress: "100%", url: body.content && body.content.video_url ? body.content.video_url : "" };
    const usage = body.usage || {};
    const completionTokens = Number(usage.completion_tokens || 0);
    const totalTokens = Number(usage.total_tokens || 0);
    if (Number.isFinite(completionTokens) && completionTokens > 0) result.completionTokens = completionTokens;
    if (Number.isFinite(totalTokens) && totalTokens > 0) result.totalTokens = totalTokens;
    return result;
  }
  if (body.status === "failed" || body.status === "expired" || body.status === "cancelled") {
    const reason = body.error && body.error.message ? body.error.message : body.status;
    return { status: "FAILURE", progress: "100%", reason: reason };
  }
  return { status: "UNKNOWN", reason: "unrecognized status: " + String(body.status || "") };
}

function artifactData(ctx) {
  const data = (ctx && ctx.data) || {};
  if (data.data && typeof data.data === "object" && data.data.task_id && Object.prototype.hasOwnProperty.call(data.data, "data")) return data.data.data || {};
  return data;
}

export function listArtifacts(task) {
  if (task.status !== "SUCCESS") return [];
  const data = artifactData(task);
  if (imageTask(task) || Array.isArray(data.data)) {
    return imageURLEntries(data).map(function (item, index) {
      const artifact = { key: "image-" + (index + 1), type: "image" };
      if (item.output_format === "png") artifact.mimeType = "image/png";
      else if (item.output_format === "jpeg") artifact.mimeType = "image/jpeg";
      return artifact;
    });
  }
  const content = data.content || {};
  const artifacts = [];
  if (trimmed(content.video_url)) artifacts.push({ key: "video", type: "video" });
  if (trimmed(content.last_frame_url)) artifacts.push({ key: "last_frame", type: "image", mimeType: "image/png" });
  return artifacts;
}

export function buildContentRequest(ctx) {
  const data = artifactData(ctx);
  let url = "";
  if (String(ctx.artifactKey || "").startsWith("image-")) {
    const entries = imageURLEntries(data);
    const index = entries.findIndex(function (_, position) {
      return ctx.artifactKey === "image-" + (position + 1);
    });
    url = index >= 0 ? trimmed(entries[index].url) : "";
  } else {
    const content = data.content || {};
    const urls = { video: content.video_url, last_frame: content.last_frame_url };
    url = trimmed(urls[ctx.artifactKey]);
  }
  if (!url) throw new Error("artifact_not_found");
  return { url: url, method: ctx.clientRequest.method, credentialless: true };
}

export function extractUsageOnComplete(task, taskResult, body) {
  if (imageTask(task)) return imageUsage(body || {}, imageProfile(task));
  if (!body || body.status !== "succeeded") return {};
  const facts = {};
  const usage = body.usage || {};
  let tokens = Number(usage.completion_tokens);
  if (!Number.isFinite(tokens) || tokens <= 0) tokens = Number(usage.total_tokens);
  if (Number.isFinite(tokens) && tokens > 0) facts.tokens = tokens;
  const content = body.content || {};
  const resolution = trimmed(content.resolution || body.resolution).toLowerCase();
  if (videoProfile(task).resolutions.includes(resolution)) facts.resolution = resolution;
  return facts;
}

export const protocols = {
  openai_responses: {
    decodeRequest: function (ctx) {
      if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
      const req = ctx.body.value;
      if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("request body must be an object");
      const model = trimmed(req.model);
      if (!model) throw new Error("model is required");
      if (req.input !== undefined && typeof req.input !== "string" && !Array.isArray(req.input)) throw new Error("input must be a string or array");
      if (req.images !== undefined && !Array.isArray(req.images)) throw new Error("images must be an array");
      const input = responsesInput(req);
      if (imageTask({ upstreamModel: ctx.upstreamModel, model: model })) {
        const prompt = input.prompt || trimmed(req.prompt);
        const listed = Array.isArray(req.image) ? req.image : req.image === undefined ? [] : [req.image];
        const images = [];
        for (const image of listed.concat(req.images || [], input.images)) {
          if (trimmed(image) && !images.includes(trimmed(image))) images.push(trimmed(image));
        }
        if (!prompt && !images.length) throw new Error("input is required");
        // Responses serves the images at artifact addresses, which need URLs.
        if (req.response_format !== undefined && req.response_format !== "url") throw new Error("response_format must be url");
        const requestBody = { model: model };
        if (prompt) requestBody.prompt = prompt;
        if (images.length) requestBody.image = images;
        for (const key of IMAGE_REQUEST_KEYS) {
          if (Object.prototype.hasOwnProperty.call(req, key)) requestBody[key] = req[key];
        }
        // Responses `background` (boolean background execution) is host-owned and never reaches Ark;
        // Ark's string `background` transparency option is available on the native route only.
        // Only Ark's documented web_search tool is forwarded; function and other Responses tools are dropped.
        if (Array.isArray(req.tools)) {
          const tools = req.tools.filter((tool) => tool && typeof tool === "object" && !Array.isArray(tool) && tool.type === "web_search");
          if (tools.length) requestBody.tools = tools.map(() => ({ type: "web_search" }));
        }
        // The model may be a mapped alias; final validation runs after channel selection.
        const converted = convertImage({ upstreamModel: ctx.upstreamModel, model: model, requestBody: requestBody });
        return { kind: "submit", model: model, action: converted.action, requestBody: requestBody };
      }
      if (req.metadata !== undefined && (!req.metadata || typeof req.metadata !== "object" || Array.isArray(req.metadata)))
        throw new Error("metadata must be an object");
      const prompt = input.prompt || trimmed(req.prompt);
      const images = [];
      for (const image of [req.image, req.input_reference].concat(req.images || [], input.images)) {
        if (trimmed(image) && !images.includes(trimmed(image))) images.push(trimmed(image));
      }
      if (!prompt && images.length === 0) throw new Error("input is required");
      const metadata = Object.assign({}, req.metadata || {});
      if (Object.prototype.hasOwnProperty.call(req, "resolution")) metadata.resolution = req.resolution;
      else if (req.size && !metadata.resolution) metadata.resolution = normalizeResolution(req.size) || "720p";
      const requestBody = { model: model, prompt: prompt, metadata: metadata };
      if (images.length) requestBody.images = images;
      if (Object.prototype.hasOwnProperty.call(req, "seconds")) requestBody.seconds = req.seconds;
      else if (Object.prototype.hasOwnProperty.call(req, "duration")) requestBody.seconds = req.duration;
      if (Object.prototype.hasOwnProperty.call(req, "size")) requestBody.size = req.size;
      const intent = { kind: "submit", model: model, action: images.length ? "image_to_video" : "text_to_video", requestBody: requestBody };
      const originTaskIds = draftTaskIds(metadata.content);
      if (originTaskIds.length) intent.originTaskIds = originTaskIds;
      return intent;
    },
    renderEvents: function (ctx, task, previousState) {
      const status = String(task.status || "UNKNOWN").toUpperCase();
      const value = Number(String(task.progress || "").replace("%", ""));
      const progress = Number.isFinite(value) && value >= 0 && value <= 100 ? value : null;
      const state = { status: status, progress: progress };
      if (status === "SUCCESS") {
        const text = responsesOutputText(ctx, task);
        const events = previousState && previousState.status === status ? [] : [{ type: "output", data: text }];
        return { events: events, state: state, done: true };
      }
      if (status === "FAILURE")
        return { events: [{ type: "error", code: "task_failed", message: task.fail_reason || "task failed" }], state: state, done: true };
      if (previousState && previousState.status === status && previousState.progress === progress) return { events: [], state: state, done: false };
      const event = { type: "progress", message: status.toLowerCase() };
      if (progress !== null) event.progress = progress;
      return { events: [event], state: state, done: false };
    },
    renderFinal: function (ctx, task) {
      return {
        output: [
          {
            type: "message",
            status: "completed",
            role: "assistant",
            content: [{ type: "output_text", text: responsesOutputText(ctx, task), annotations: [], logprobs: [] }],
          },
        ],
        metadata: { vendor: "doubao" },
      };
    },
  },
  // OpenAI Images API. The host pins ctx.model, returns the synchronous result
  // inline and owns response_format. Requests map onto the same Ark body as the
  // native route, so validation and usage facts are identical.
  openai_image: {
    decodeRequest: function (ctx) {
      const model = trimmed(ctx.model);
      if (!model) throw new Error("model is required");
      let req = {};
      const uploads = [];
      if (ctx.body && ctx.body.kind === "json") {
        req = ctx.body.value;
        if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("request body must be an object");
      } else if (ctx.body && ctx.body.kind === "multipart") {
        const fields = ctx.body.fields || {};
        for (const name of Object.keys(fields)) {
          if (fields[name].length > 1) throw new Error(name + " must be provided once");
          req[name] = fields[name][0];
        }
        for (const key of ["n", "seed", "guidance_scale"]) {
          if (req[key] !== undefined) req[key] = Number(req[key]);
        }
        for (const key of ["stream", "watermark", "optimize_prompt", "layer_decomposition"]) {
          if (req[key] === undefined) continue;
          if (req[key] !== "true" && req[key] !== "false") throw new Error(key + " must be true or false");
          req[key] = req[key] === "true";
        }
        for (const key of ["optimize_prompt_options", "sequential_image_generation_options", "layer_decomposition_options", "tools"]) {
          if (req[key] === undefined) continue;
          try {
            req[key] = JSON.parse(req[key]);
          } catch (e) {
            throw new Error(key + " must be a JSON string");
          }
        }
        for (const file of ctx.body.files || []) {
          if (!/^image(\[\d*\])?$/.test(file.field)) throw new Error(file.field + " is not supported");
          // Ark reads Base64 references only as data:image/<lowercase format>;base64 URLs.
          const mimeType = trimmed(file.mimeType).toLowerCase();
          uploads.push({
            __fileRef: file.ref,
            encoding: "dataUrl",
            mimeType: /^image\/[a-z0-9.+-]+$/.test(mimeType) ? mimeType : "image/png",
            maxBytes: MAX_INPUT_IMAGE_BYTES,
          });
        }
      } else throw new Error("JSON or multipart body required");
      if (req.stream !== undefined && req.stream !== false)
        throw new Error("stream is not supported; the complete image response is returned once all images are generated");
      if (req.response_format !== undefined && req.response_format !== "url" && req.response_format !== "b64_json")
        throw new Error("response_format must be url or b64_json");
      // Seedream has no per-request image count; multiple images come from group generation.
      if (req.n !== undefined && req.n !== null && req.n !== 1) throw new Error("n must be 1; use sequential_image_generation for multiple images");
      if (req.mask !== undefined) throw new Error("mask is not supported");
      const requestBody = { model: model };
      for (const key of IMAGE_REQUEST_KEYS.concat(["prompt", "image", "background", "tools"])) {
        // The host inlines b64_json from the upstream URLs; Ark always answers with URLs.
        if (key !== "response_format" && Object.prototype.hasOwnProperty.call(req, key)) requestBody[key] = req[key];
      }
      if (uploads.length) requestBody.image = [].concat(requestBody.image === undefined ? [] : requestBody.image, uploads);
      const converted = convertImage({ model: model, requestBody: requestBody });
      if (ctx.operation === "edit" && converted.action !== "image_to_image") throw new Error("image is required");
      return { kind: "submit", model: model, action: converted.action, requestBody: requestBody };
    },
    render: function (ctx, task) {
      return {
        created: task.created_at,
        data: imageURLEntries(artifactData(task)).map(function (item) {
          return Object.assign({}, item, { url: trimmed(item.url) });
        }),
      };
    },
  },
};

const legacyRenderers = {
  openai_video: function (task) {
    const data = task.data || {};
    const statusMap = { NOT_START: "queued", SUBMITTED: "queued", QUEUED: "queued", IN_PROGRESS: "in_progress", SUCCESS: "completed", FAILURE: "failed" };
    const output = {
      id: task.task_id,
      object: "video",
      model: task.properties ? task.properties.origin_model_name || "" : "",
      status: statusMap[task.status] || "unknown",
      progress: Number(String(task.progress || "0").replace("%", "")),
      created_at: task.created_at,
      completed_at: task.updated_at,
    };
    if (data.status === "failed") output.error = { message: data.error ? data.error.message || "" : "", code: data.error ? data.error.code || "" : "" };
    return output;
  },
};

protocols.openai_video = {
  decodeRequest: function (ctx) {
    if (!ctx.body || (ctx.body.kind !== "json" && ctx.body.kind !== "multipart")) throw new Error("JSON or multipart body required");
    if (ctx.body.kind === "json") {
      if (!ctx.body.value || Array.isArray(ctx.body.value)) throw new Error("JSON object required");
      const req = ctx.body.value;
      const seconds = req.seconds === undefined ? req.duration : req.seconds;
      if (seconds !== undefined && Number(seconds) !== -1 && (!Number.isFinite(Number(seconds)) || Number(seconds) <= 0 || Number(seconds) > 3600))
        throw new Error("seconds must be -1 or between 1 and 3600");
      const requestBody = Object.assign({}, req, { model: ctx.model });
      // vendorBody carries a native request's own body; clients of this protocol cannot set it.
      delete requestBody.vendorBody;
      // buildSubmitRequest reads seconds; duration is accepted as its alias.
      if (seconds !== undefined) requestBody.seconds = seconds;
      const intent = {
        kind: "submit",
        model: ctx.model,
        action: req.input_reference || req.image ? "image_to_video" : "text_to_video",
        requestBody: requestBody,
      };
      const originTaskIds = draftTaskIds((req.metadata || {}).content);
      if (originTaskIds.length) intent.originTaskIds = originTaskIds;
      return intent;
    }
    const first = function (name) {
      const values = (ctx.body.fields || {})[name] || [];
      if (values.length > 1) throw new Error(name + " must be provided once");
      return values[0];
    };
    const req = {};
    const fields = ctx.body.fields || {};
    for (const name of Object.keys(fields)) {
      req[name] = first(name);
    }
    if (req.metadata !== undefined) {
      let parsed;
      try {
        parsed = JSON.parse(req.metadata);
      } catch (e) {
        throw new Error("metadata must be a JSON object string");
      }
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error("metadata must be a JSON object string");
      req.metadata = parsed;
    }
    if ((ctx.body.files || []).length) throw new Error("Doubao requires image and video references to be URLs inside metadata.content");
    if (req.seconds !== undefined) req.seconds = Number(req.seconds);
    else if (req.duration !== undefined) req.seconds = Number(req.duration);
    const seconds = req.seconds === undefined ? req.duration : req.seconds;
    if (seconds !== undefined && Number(seconds) !== -1 && (!Number.isFinite(Number(seconds)) || Number(seconds) <= 0 || Number(seconds) > 3600))
      throw new Error("seconds must be -1 or between 1 and 3600");
    // vendorBody carries a native request's own body; clients of this protocol cannot set it.
    delete req.vendorBody;
    const intent = {
      kind: "submit",
      model: ctx.model,
      action: req.input_reference || req.image ? "image_to_video" : "text_to_video",
      requestBody: Object.assign({}, req, { model: ctx.model }),
    };
    const originTaskIds = draftTaskIds((req.metadata || {}).content);
    if (originTaskIds.length) intent.originTaskIds = originTaskIds;
    return intent;
  },
  render: function (ctx, task) {
    return legacyRenderers.openai_video(task);
  },
};
