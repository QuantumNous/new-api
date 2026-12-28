// TD catalog, 2026-12-15. Limits are images, videos, audio clips and total media.
// Keep explicit gateway defaults for models whose vendor default is automatic duration.
const UPSCALE = "topaz-starlight2.6";
const VIDEO_MODELS = {
  "wan3.0-video": {
    upstream: "wan3.0-video", seconds: 5, min: 2, max: 30, maxPrompt: 20000,
    resolution: "720P", resolutions: ["1080P", "480P", "720P"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [10, 5, 5, 20], file: true,
    options: ["audio", "prompt_extend", "seed", "watermark"],
  },
  "doubao-seedance-2-0-260128": {
    upstream: "doubao-seedance-2-0-260128", seconds: 5, min: 4, max: 15, maxPrompt: 30000,
    resolution: "720p", resolutions: ["1080p", "480p", "4k", "720p"], unpriced4k: true,
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [9, 3, 3, 15],
    options: ["execution_expires_after", "generate_audio", "priority", "return_last_frame", "watermark"],
  },
  "doubao-seedance-2-5-260628": {
    upstream: "doubao-seedance-2-5-260628", seconds: 5, min: 4, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["1080p", "480p", "4k", "720p"], unpriced4k: true,
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [30, 10, 10, 50], mov: true,
    options: ["draft", "execution_expires_after", "generate_audio", "omni_reference_task_type", "output_format", "priority", "return_last_frame", "watermark"],
  },
  "minimax-h3-tack": {
    upstream: "minimax h3", seconds: 5, min: 4, max: 15, maxPrompt: 7000,
    resolution: "768P", resolutions: ["1080P", "2K", "480P", "768P"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [9, 3, 3, 12],
    options: ["aigc_watermark", "context_ir_enabled"],
  },
  "muse-video": {
    upstream: "muse-video", seconds: 10, min: 10, max: 60, maxPrompt: 4000, durations: [10, 20, 30, 40, 50, 60],
    resolution: "720p", resolutions: ["720p"],
    ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"], limits: [9, 0, 0, 9],
    options: [],
  },
  "seedance-2.5-flash-single": {
    upstream: "seedance-2.5-flash single", seconds: 4, min: 4, max: 30, maxPrompt: 8000,
    resolution: "720p", resolutions: ["720p"],
    ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"], limits: [10, 0, 5, 15], noFrames: true,
    options: [],
  },
  "seedance-2.0-mini-or-s": {
    upstream: "seedance-2.0-mini OR-s", seconds: 5, min: 4, max: 15, maxPrompt: 8000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [9, 0, 3, 12], noFrames: true,
    options: [],
  },
  "seedance-2.0-fast-or-s": {
    upstream: "seedance-2.0-fast OR-s", seconds: 5, min: 4, max: 15, maxPrompt: 8000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [9, 0, 3, 12], noFrames: true,
    options: [],
  },
  "seedance-2.0-mini-or-t": {
    upstream: "seedance-2-0-mini OR-t", seconds: 5, min: 4, max: 15, maxPrompt: 8000,
    resolution: "480p", resolutions: ["480p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [9, 0, 3, 12], noFrames: true,
    options: [],
  },
  "seedance-2.0-fast-or-t": {
    upstream: "seedance-2.0-fast OR-t", seconds: 5, min: 4, max: 15, maxPrompt: 8000,
    resolution: "480p", resolutions: ["480p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [9, 0, 3, 12], noFrames: true,
    options: [],
  },
  "wan3.0-video-prime": {
    upstream: "wan3.0-video-prime", seconds: 5, min: 2, max: 30, maxPrompt: 20000,
    resolution: "1080P", resolutions: ["1080P", "480P", "720P"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [10, 5, 5, 20], file: true,
    options: [],
  },
  "seedance-2.5-sec": {
    upstream: "seedance-2.5 sec", seconds: 4, min: 4, max: 30, maxPrompt: 15000,
    resolution: "480p", resolutions: ["1080p", "480p", "4k", "720p"],
    ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"], limits: [30, 10, 10, 50], noFrames: true,
    options: [],
  },
  "seedance-2.5-stable": {
    upstream: "seedance-2.5 stable", seconds: 5, min: 5, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["1080p", "480p", "4k", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [30, 10, 10, 50], noFrames: true,
    options: [],
  },
  "seedance-2.5-or-s": {
    upstream: "seedance-2.5 OR-s", seconds: 5, min: 5, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["1080p", "480p", "4k", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [30, 10, 10, 30], noFrames: true,
    options: [],
  },
  "seedance-2.5-flash-or-s": {
    upstream: "seedance-2.5-flash OR-s", seconds: 5, min: 5, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [30, 10, 10, 30], noFrames: true,
    options: [],
  },
  "doubao-seedance-2-5-flash-261115": {
    upstream: "doubao-seedance-2-5-flash-261115", seconds: 5, min: 4, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [10, 5, 5, 20],
    options: ["generate_audio"],
  },
  "magi-2": {
    upstream: "MAGI-2", seconds: 5, min: 4, max: 30, maxPrompt: 15000,
    resolution: "1080p", resolutions: ["1080p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [10, 5, 5, 20],
    options: ["generate_audio"],
  },
  "veo3.1-lite": {
    upstream: "Veo3.1-Lite", seconds: 8, min: 8, max: 8, maxPrompt: 10000,
    resolution: "720p", resolutions: ["720p"],
    ratios: ["16:9", "9:16"], limits: [3, 0, 0, 3],
    options: [],
  },
  "veo3.1-lite-hd": {
    upstream: "Veo3.1-Lite-HD", seconds: 8, min: 8, max: 8, maxPrompt: 10000,
    resolution: "1080p", resolutions: ["1080p"],
    ratios: ["16:9", "9:16"], limits: [3, 0, 0, 3],
    options: [],
  },
  "seedance-2.5-flash-sec": {
    upstream: "seedance-2.5-flash sec", seconds: 4, min: 4, max: 30, maxPrompt: 15000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"], limits: [10, 5, 5, 20], noFrames: true,
    options: [],
  },
  "happywan": {
    upstream: "HappyWan", seconds: 5, min: 4, max: 45, maxPrompt: 20000,
    resolution: "720p", resolutions: ["1080p", "480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [50, 5, 5, 70],
    options: [],
  },
  "happywan-or": {
    upstream: "HappyWan OR", seconds: 5, min: 4, max: 45, maxPrompt: 20000,
    resolution: "720p", resolutions: ["1080p", "480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [50, 5, 5, 70],
    options: [],
  },
  "happywan-prime": {
    upstream: "HappyWan-prime", seconds: 5, min: 4, max: 45, maxPrompt: 20000,
    resolution: "720p", resolutions: ["1080p", "480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [50, 5, 5, 70],
    options: [],
  },
  "kling-4.0-flash": {
    upstream: "kling-4.0-flash", seconds: 3, min: 3, max: 20, maxPrompt: 10000,
    resolution: "720p", resolutions: ["720p"],
    ratios: ["16:9", "1:1", "21:9", "9:16", "adaptive"], limits: [12, 1, 0, 13],
    options: ["negative_prompt"],
  },
  "kling-4.0-tack": {
    upstream: "kling-4.0", seconds: 3, min: 3, max: 30, maxPrompt: 10000,
    resolution: "720p", resolutions: ["1080p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "9:16", "adaptive"], limits: [12, 5, 0, 13],
    options: ["negative_prompt"],
  },
  "gemini-omni-flash-tack": {
    upstream: "Gemini Omni Flash", seconds: 10, min: 10, max: 10, maxPrompt: 10000,
    resolution: "720p", resolutions: ["720p"],
    ratios: ["16:9", "9:16"], limits: [7, 7, 0, 7],
    options: [],
  },
  "gemini-omni-1.2-flash-tack": {
    upstream: "Gemini Omni 1.2 Flash", seconds: 10, min: 10, max: 10, maxPrompt: 10000,
    resolution: "720p", resolutions: ["720p"],
    ratios: ["16:9", "9:16"], limits: [7, 0, 0, 7], noFrames: true,
    options: [],
  },
  "seedance-2.5-jm": {
    upstream: "seedance-2.5 jm", seconds: 5, min: 4, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["1080p", "480p", "4k", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [30, 10, 10, 50],
    options: ["draft", "generate_audio", "omni_reference_task_type", "output_format", "return_last_frame", "watermark"],
  },
  "seedance-2.5-flash-jm": {
    upstream: "seedance-2.5-flash jm", seconds: 5, min: 4, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [10, 5, 5, 20],
    options: ["generate_audio", "omni_reference_task_type", "output_format", "return_last_frame", "watermark"],
  },
  "seedance-2.0-fast-jm": {
    upstream: "seedance-2.0-fast jm", seconds: 5, min: 4, max: 15, maxPrompt: 30000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [9, 3, 3, 15],
    options: ["generate_audio", "return_last_frame", "watermark"],
  },
  "seedance-2.0-mini-jm": {
    upstream: "seedance-2.0-mini jm", seconds: 5, min: 4, max: 15, maxPrompt: 30000,
    resolution: "720p", resolutions: ["480p", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [9, 3, 3, 15],
    options: ["generate_audio", "return_last_frame", "watermark"],
  },
  "seedance-2.0-jm": {
    upstream: "seedance-2.0 jm", seconds: 5, min: 4, max: 15, maxPrompt: 30000,
    resolution: "720p", resolutions: ["1080p", "480p", "4k", "720p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16", "adaptive"], limits: [9, 3, 3, 15],
    options: ["generate_audio", "return_last_frame", "watermark"],
  },
  "kling-4.5": {
    upstream: "kling-4.5", seconds: 5, min: 4, max: 45, maxPrompt: 22000,
    resolution: "480p", resolutions: ["1080p", "480p"],
    ratios: ["16:9", "1:1", "21:9", "3:4", "4:3", "9:16"], limits: [2, 0, 0, 2], noMulti: true,
    options: [],
  },
  "seedance-2.6-special": {
    upstream: "seedance-2.6 Special", seconds: 5, min: 4, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["720p", "1080p", "4k"], billing: "input_output",
    ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"], limits: [0, 0, 0, 0], options: [],
  },
  "seedance-2.6-flash-jm": {
    upstream: "seedance-2.6-flash jm", seconds: 5, min: 4, max: 30, maxPrompt: 30000,
    resolution: "720p", resolutions: ["480p", "720p", "1080p"], billing: "reference_tier",
    ratios: ["16:9", "1:1", "3:4", "4:3", "9:16"], limits: [0, 5, 0, 5], options: [],
  },
  "pixverse-v7-or": {
    upstream: "PixVerse-V7 OR", seconds: 5, min: 4, max: 60, maxPrompt: 20000,
    resolution: "720p", resolutions: ["480p", "720p", "1080p", "2k"], billing: "input_output",
    ratios: ["16:9", "1:1", "21:9", "2:3", "3:2", "3:4", "4:3", "9:16"], limits: [0, 0, 0, 0],
    options: [],
  },
  "pixverse-v7-or-t": {
    upstream: "PixVerse-V7 OR-t", seconds: 5, min: 3, max: 60, maxPrompt: 20000,
    resolution: "720p", resolutions: ["720p"],
    ratios: ["16:9", "1:1", "21:9", "2:3", "3:2", "3:4", "4:3", "9:16"], limits: [30, 5, 5, 40],
    options: [],
  },
  "pixverse-v7": {
    upstream: "PixVerse-V7", seconds: 5, min: 4, max: 60, maxPrompt: 20000,
    resolution: "720p", resolutions: ["1080p", "2k", "480p", "720p"], billing: "input_output",
    ratios: ["16:9", "1:1", "21:9", "2:3", "3:2", "3:4", "4:3", "9:16"], limits: [0, 0, 0, 0],
    options: ["generate_audio"],
  },
};

const RESOLUTION_ORDER = ["480p", "720p", "768p", "1080p", "2k", "4k"];
const VIDEO_SECONDS = {
  type: "number", unit: "second",
  description: { en: "Video generation unit price", zh: "视频生成单价" },
};
const VIDEO_REQUESTS = {
  type: "number", unit: "count", unitLabel: { en: "request", zh: "次" },
  description: { en: "Video generation unit price", zh: "视频生成单价" },
};
const PAID_REFERENCES = {
  type: "number", unit: "count", unitLabel: { en: "image", zh: "张" },
  description: { en: "Additional reference image unit price", zh: "超额参考图单价" },
};

export const meta = {
  apiVersion: 1,
  key: "tack2ai-video",
  name: "Tack2AI TD Video",
  icon: "text:TD",
  description: {
    en: "Tack2AI video generation and upscaling",
    zh: "源点动力视频生成与超分",
  },
  version: "1.3.2",
  author: { name: "Yep" },
  baseUrl: "https://ai.tack2ai.cn",
  models: Object.keys(VIDEO_MODELS).concat(UPSCALE),
  fetchMode: "per_task",
  upstreams: ["vendor"],
  usageProfiles: [
    ...Object.entries(VIDEO_MODELS).map(([model, spec]) => {
      const resolutions = spec.resolutions.map((value) => value.toLowerCase());
      const schema = {
        seconds: VIDEO_SECONDS,
        videos: VIDEO_REQUESTS,
        resolution: {
          enum: RESOLUTION_ORDER.filter((value) => resolutions.includes(value) && !(value === "4k" && spec.unpriced4k)),
          description: { en: "Output video resolution", zh: "输出视频分辨率" },
        },
      };
      if (model === "minimax-h3-tack") schema.reference_count = PAID_REFERENCES;
      if (spec.billing === "input_output") {
        schema.input_video_seconds = {
          type: "number", unit: "second",
          description: { en: "Reference video input unit price", zh: "参考视频输入单价" },
        };
      }
      if (spec.billing === "reference_tier") {
        schema.output_video_seconds = VIDEO_SECONDS;
        schema.video_count = {
          type: "number", unit: "count", unitLabel: { en: "video", zh: "段" },
          description: { en: "Reference video unit price", zh: "参考视频单价" },
        };
      }
      return { models: [model], schema };
    }),
    {
      models: [UPSCALE],
      schema: {
        source_seconds: {
          type: "number",
          unit: "second",
          description: { en: "Video upscaling unit price", zh: "视频超分单价" },
        },
      },
    },
  ],
  protocols: ["openai_video"],
};

function videoFields(ctx) {
  if (ctx.body?.kind === "json") {
    const body = ctx.body.value;
    if (!body || typeof body !== "object" || Array.isArray(body)) throw new Error("Expected a JSON object");
    return body;
  }
  if (ctx.body?.kind !== "multipart") throw new Error("Use JSON or multipart form data");
  const req = {};
  for (const [name, values] of Object.entries(ctx.body.fields || {})) {
    if (name === "__proto__" || values.length !== 1) throw new Error("Invalid multipart field " + name);
    req[name] = ["metadata", "parameters", "input", "references"].includes(name) ? JSON.parse(values[0]) : values[0];
  }
  return req;
}

function integer(value, field) {
  if (typeof value === "string" && /^\d+$/.test(value)) value = Number(value);
  if (!Number.isSafeInteger(value)) throw new Error(field + " must be an integer");
  return value;
}

function videoDuration(req, spec) {
  const seconds = req.seconds === undefined ? undefined : integer(req.seconds, "seconds");
  const duration = req.duration === undefined ? undefined : integer(req.duration, "duration");
  if (seconds !== undefined && duration !== undefined && duration !== seconds) throw new Error("Conflicting video durations");
  const value = duration ?? seconds ?? spec.seconds;
  if (value < spec.min || value > spec.max || (spec.durations && !spec.durations.includes(value))) {
    throw new Error("Choose a fixed duration supported by this video model");
  }
  return value;
}

const LANDSCAPE = {
  "854x480": "480p", "1280x720": "720p", "1366x768": "768p", "1920x1080": "1080p",
  "2560x1440": "2k", "3840x2160": "4k",
};

function videoDimensions(req, spec) {
  let ratio = req.ratio ?? req.aspect_ratio;
  if (req.aspect_ratio !== undefined && req.aspect_ratio !== ratio) throw new Error("Conflicting video ratios");
  let size = req.size;
  if (typeof size === "string" && (/^\d+:\d+$/.test(size) || size === "adaptive")) {
    if (ratio !== undefined && ratio !== size) throw new Error("Conflicting video ratios");
    ratio = size;
    size = undefined;
  } else if (typeof size === "string" && /^\d+x\d+$/i.test(size)) {
    const [w, h] = size.toLowerCase().split("x").map(Number);
    const aspect = w > h ? "16:9" : "9:16";
    if (ratio !== undefined && ratio !== aspect) throw new Error("Pixel size conflicts with ratio");
    ratio = aspect;
    size = LANDSCAPE[Math.max(w, h) + "x" + Math.min(w, h)];
    if (!size) throw new Error("Unsupported pixel size, use resolution and aspect_ratio");
  }
  let resolution;
  for (const value of [req.resolution, req.resolution_name, size]) {
    if (value === undefined) continue;
    if (typeof value !== "string") throw new Error("Invalid video resolution");
    // Canvas stores the 2K and 4K price selectors as 1440p and 2160p.
    const raw = value.trim().toLowerCase();
    const normalized = raw === "1440p" ? "2k" : raw === "2160p" ? "4k" : raw;
    const tier = spec.resolutions.find((item) => item.toLowerCase() === normalized);
    if (!tier || (resolution && resolution !== tier)) throw new Error("Unsupported or conflicting video resolution");
    resolution = tier;
  }
  if (spec.unpriced4k && resolution === "4k") throw new Error("4K pricing is not configured for this model");
  if (ratio !== undefined && !spec.ratios.includes(ratio)) throw new Error("Unsupported video aspect ratio");
  const result = { resolution: resolution || spec.resolution };
  if (ratio !== undefined) result.ratio = ratio;
  return result;
}

const MEDIA_FIELDS = {
  input_reference: "reference_image", image: "reference_image", images: "reference_image",
  reference_images: "reference_image", reference_videos: "reference_video", reference_audios: "reference_audio",
  first_frame: "first_frame", last_frame: "last_frame", references: "",
};
const IMAGE_TYPES = ["reference_image", "first_frame", "last_frame"];

function referenceMedia(req) {
  if (req.input !== undefined && !Array.isArray(req.input?.media)) throw new Error("input.media must be an array");
  const media = [];
  for (const [field, defaultType] of Object.entries(MEDIA_FIELDS)) {
    const value = req[field];
    if (value === undefined) continue;
    for (const entry of Array.isArray(value) ? value : [value]) {
      const type = entry?.role || entry?.type || defaultType;
      const role = ["image", "video", "audio"].includes(type) ? "reference_" + type : type;
      const url = typeof entry === "string" ? entry : entry?.url ?? entry?.image_url ?? entry?.video_url ?? entry?.audio_url;
      media.push({ type: role, url });
    }
  }
  if (req.input) {
    if (media.length) throw new Error("Choose either input.media or OpenAI references");
    for (const item of req.input.media) media.push({ type: item?.type, url: item?.url });
  }
  for (const item of media) {
    if (typeof item.url !== "string" || !/^https?:\/\/[^\s/]+\/\S+$/i.test(item.url)) throw new Error("Reference media requires public URLs");
  }
  return media;
}

function referenceMode(media, requested, spec, parameters) {
  const types = media.map((item) => item.type);
  if (types.some((type) => !IMAGE_TYPES.includes(type) && !["reference_audio", "reference_video", "link", "file"].includes(type))) {
    throw new Error("Invalid reference media type");
  }
  const [images, videos, audios, total] = spec.limits;
  if (types.length > total || types.filter((type) => IMAGE_TYPES.includes(type)).length > images ||
      types.filter((type) => type === "reference_video").length > videos || types.filter((type) => type === "reference_audio").length > audios) {
    throw new Error("Reference media exceeds this model's limits");
  }
  const files = types.filter((type) => type === "file" || type === "link").length;
  if (files && (!spec.file || files > 1 || parameters.prompt_extend === false)) throw new Error("Unsupported document reference");
  let mode;
  if (!types.length) mode = "text_to_video";
  else if (types.includes("first_frame") || types.includes("last_frame")) {
    if (spec.noFrames || types.length !== 2 || !types.includes("first_frame") || !types.includes("last_frame")) {
      throw new Error("This mode requires a supported first and last frame pair");
    }
    mode = "first_last_frame";
  } else if (types.length === 1 && types[0] === "reference_image" && requested !== "multi_ref") mode = "image_to_video";
  else {
    if (spec.noMulti) throw new Error("This model does not support multi-reference video");
    mode = "multi_ref";
  }
  if (requested !== undefined && mode !== requested) throw new Error("Video mode conflicts with reference media");
  return mode;
}

const OPTION_NAMES = [...new Set(Object.values(VIDEO_MODELS).flatMap((spec) => spec.options))];
const RANGES = { seed: [-1, 2147483647], execution_expires_after: [3600, 259200], priority: [0, 9] };
function videoParameters(req, spec) {
  const result = {};
  const direct = {};
  for (const name of OPTION_NAMES) if (req[name] !== undefined) direct[name] = req[name];
  for (const obj of [req.metadata, req.parameters, direct]) {
    if (obj === undefined) continue;
    if (!obj || typeof obj !== "object" || Array.isArray(obj)) throw new Error("Video parameters must be an object");
    for (const [field, value] of Object.entries(obj)) {
      let key = field;
      if (key === "generate_audio" && spec.options.includes("audio")) key = "audio";
      if (key === "watermark" && spec.options.includes("aigc_watermark")) key = "aigc_watermark";
      if (!spec.options.includes(key)) throw new Error("Unsupported video parameter: " + field);
      if (RANGES[key]) {
        const number = integer(value, field);
        const [lo, hi] = RANGES[key];
        if (number < lo || number > hi) throw new Error("Out of range: " + field);
        result[key] = number;
        continue;
      }
      if (key === "negative_prompt") {
        if (typeof value !== "string" || Array.from(value).length > 4000) throw new Error("Invalid negative prompt");
      } else if (key === "output_format") {
        if (value !== "mp4" && !(spec.mov && value === "mov")) throw new Error("Invalid video output format");
      } else if (key === "omni_reference_task_type") {
        if (!["auto", "edit", "extend", "reference"].includes(value)) throw new Error("Invalid reference task type");
      } else if (typeof value !== "boolean") throw new Error(field + " must be a boolean");
      result[key] = value;
    }
  }
  return result;
}

function videoUpscale(req, media) {
  if (media.length !== 1 || media[0].type !== "reference_video") throw new Error("Upscaling requires one source video URL");
  const allowed = ["model", "input", "references", "reference_videos", "parameters"];
  if (Object.keys(req).some((field) => !allowed.includes(field))) throw new Error("Unsupported video upscale field");
  const body = { model: UPSCALE, input: { media } };
  if (req.parameters !== undefined) {
    if (!req.parameters || Array.isArray(req.parameters) || typeof req.parameters !== "object") throw new Error("Invalid upscale parameters");
    for (const [key, value] of Object.entries(req.parameters)) {
      if (!["scale", "enhancement_strength"].includes(key) || !Number.isFinite(value)) throw new Error("Invalid upscale parameter");
    }
    body.parameters = req.parameters;
  }
  return body;
}

const METERED_FIELDS = [
  "model", "prompt", "mode", "seconds", "duration", "size", "resolution", "resolution_name",
  "ratio", "aspect_ratio", "n", "videos", "variants", "metadata", "parameters",
];
const VIDEO_REFERENCE_FIELDS = ["reference_videos", "references", "input"];

function validateMeteredRequest(req, spec, files, media) {
  if (files.length) throw new Error("File uploads are disabled for this video model");
  for (const field of Object.keys(req)) {
    if (METERED_FIELDS.includes(field) || spec.options.includes(field)) continue;
    if (spec.billing === "reference_tier" && VIDEO_REFERENCE_FIELDS.includes(field)) continue;
    throw new Error("Unsupported field for this video model: " + field);
  }
  if (req.input !== undefined && (!req.input || Array.isArray(req.input) || typeof req.input !== "object")) {
    throw new Error("Invalid input object");
  }
  if (req.input && Object.keys(req.input).some((field) => field !== "media")) {
    throw new Error("Only input.media is supported");
  }
  if (media.some((item) => item.type !== "reference_video")) {
    throw new Error("Only explicit reference video URLs are supported");
  }
}

function decodeRequest(ctx) {
  const req = videoFields(ctx);
  const model = ctx.model || req.model;
  const files = ctx.body.files || [];
  const media = referenceMedia(req);
  if (model === UPSCALE) {
    if (files.length) throw new Error("Upscaling requires a public source URL");
    return { kind: "submit", model, action: "video_upscale", requestBody: videoUpscale(req, media) };
  }
  if (!Object.prototype.hasOwnProperty.call(VIDEO_MODELS, model)) throw new Error("Unsupported video model");
  const spec = VIDEO_MODELS[model];
  if (spec.billing) validateMeteredRequest(req, spec, files, media);
  for (const field of ["n", "videos", "variants"]) {
    if (req[field] !== undefined && integer(req[field], field) !== 1) throw new Error("Submit exactly one video per task");
  }
  if (typeof req.prompt !== "string" || !req.prompt.trim() || Array.from(req.prompt).length > spec.maxPrompt) throw new Error("Invalid video prompt");
  const parameters = videoParameters(req, spec);
  const body = { model: spec.upstream, prompt: req.prompt, duration: videoDuration(req, spec), ...videoDimensions(req, spec) };
  if (files.length) {
    if (files.length !== 1 || files[0].field !== "input_reference" || media.length || Object.keys(parameters).length ||
        (req.mode !== undefined && req.mode !== "image_to_video") || typeof req.size !== "string" || !/^\d+x\d+$/.test(req.size)) {
      throw new Error("For uploads use one input_reference and pixel size, or use public reference URLs");
    }
    body.mode = "image_to_video";
    body.pixelSize = req.size;
  } else {
    body.mode = referenceMode(media, req.mode, spec, parameters);
    if (media.length) body.input = { media };
    if (Object.keys(parameters).length) body.parameters = parameters;
  }
  return { kind: "submit", model, action: body.mode, requestBody: body };
}

// publicTaskId is allocated once per gateway submission and survives channel retries.
function submitHeaders(ctx) {
  const hash = utils.sha256(ctx.publicTaskId + ":" + (ctx.upstreamModel || ctx.model));
  const key = hash.slice(0, 8) + "-" + hash.slice(8, 12) + "-4" + hash.slice(13, 16) + "-8" + hash.slice(17, 20) + "-" + hash.slice(20, 32);
  return { Authorization: "Bearer " + ctx.apiKey, "Idempotency-Key": key };
}

export function buildSubmitRequest(ctx) {
  const body = ctx.requestBody;
  const expected = ctx.model === UPSCALE ? UPSCALE : VIDEO_MODELS[ctx.model].upstream;
  if (body.model !== expected || (ctx.upstreamModel && ctx.upstreamModel !== ctx.model && ctx.upstreamModel !== expected)) {
    throw new Error("Video model mapping mismatch");
  }
  const headers = submitHeaders(ctx);
  const base = ctx.baseUrl.replace(/\/+$/, "");
  if (ctx.files?.length) {
    const file = ctx.files[0];
    const parts = [
      { name: "model", value: body.model },
      { name: "prompt", value: body.prompt },
      { name: "seconds", value: String(body.duration) },
      { name: "size", value: body.pixelSize },
      { name: "input_reference", fileRef: file.ref, filename: file.filename },
    ];
    return { method: "POST", url: base + "/openai/v1/videos", headers, bodyType: "multipart", parts };
  }
  headers["Content-Type"] = "application/json";
  headers["X-TD-Contract"] = ctx.model === UPSCALE ? "td.video-upscale.v1" : "td.video.v1";
  return { method: "POST", url: base + "/v1/videos", headers, body };
}

export function extractUsage(ctx) {
  // The source length is measured by TD. Never accept a duration supplied by the client for Topaz.
  if (ctx.model === UPSCALE) return { source_seconds: 180 };
  const body = ctx.requestBody;
  const usage = { videos: 1, seconds: body.duration, resolution: body.resolution.toLowerCase() };
  if (!Object.prototype.hasOwnProperty.call(VIDEO_MODELS, ctx.model)) {
    throw new Error("Unsupported video model");
  }
  const spec = VIDEO_MODELS[ctx.model];
  if (spec?.billing) {
    if (ctx.usagePurpose === "billing_ratios") throw new Error("This model requires task usage pricing");
    const media = body.input?.media ?? [];
    if (spec.billing === "input_output") {
      if (media.length) throw new Error("References require verified input video duration");
      usage.input_video_seconds = 0;
    } else if (spec.billing === "reference_tier") {
      usage.video_count = media.length;
      usage.output_video_seconds = body.duration;
    }
  }
  if (ctx.model === "minimax-h3-tack") {
    const images = body.input?.media.filter((item) => IMAGE_TYPES.includes(item.type)).length ?? 0;
    usage.reference_count = Math.max(0, images - 5);
  }
  return usage;
}

export function extractUsageOnComplete(ctx, result, body) {
  if (ctx.model !== UPSCALE || result.status !== "SUCCESS") return {};
  const duration = body?.usage?.source_video_duration ?? body?.source_video_duration;
  if (!Number.isFinite(duration) || duration <= 0 || duration > 180) return {};
  return { source_seconds: duration };
}

export function parseSubmitResponse(ctx, response) {
  const body = response.body;
  const taskId = body?.id || body?.task_id;
  if (body?.error || ["failed", "cancelled", "canceled"].includes(body?.status)) {
    const reason = body.error?.message || body.fail_reason || "Video task failed";
    return { taskId: taskId || ctx.publicTaskId, taskData: {}, immediate: { status: "FAILURE", reason } };
  }
  if (typeof taskId !== "string" || !taskId.trim()) throw new Error("Video submission returned no task ID");
  return { taskId: taskId.trim(), taskData: body };
}

export function buildQueryRequest(ctx) {
  return {
    url: ctx.baseUrl.replace(/\/+$/, "") + "/v1/videos/" + encodeURIComponent(ctx.taskId),
    method: "GET",
    headers: { Authorization: "Bearer " + ctx.apiKey, Accept: "application/json" },
  };
}

export function parseTaskResult(ctx, body) {
  const id = body?.id || body?.task_id;
  if (id && id !== ctx.taskId) return { status: "UNKNOWN", reason: "Video task ID mismatch" };
  const status = String(body?.status || "").toLowerCase();
  if (["completed", "succeeded"].includes(status)) return { status: "SUCCESS", progress: "100%" };
  if (["failed", "cancelled", "canceled"].includes(status)) {
    return { status: "FAILURE", reason: body.error?.message || body.fail_reason || "Video generation failed" };
  }
  if (["queued", "pending", "submitted"].includes(status)) return { status: "QUEUED" };
  if (!["processing", "in_progress", "running", "generating", "archiving", "finalizing", "uploading", "saving", "rendering"].includes(status)) return { status: "UNKNOWN", reason: "Unrecognized video task status" };
  const result = { status: "IN_PROGRESS" };
  const progress = Number(body.progress);
  if (progress > 0 && progress < 100) result.progress = progress + "%";
  return result;
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" ? [{ key: "video", type: "video" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  const url = ctx.baseUrl.replace(/\/+$/, "") + "/v1/videos/" + encodeURIComponent(ctx.upstreamTaskId) + "/content";
  // Resolve the documented redirect before handing the signed object URL to the media proxy.
  const probe = utils.fetch({
    url, method: "GET", responseType: "bytes", headers: { Authorization: "Bearer " + ctx.apiKey, Range: "bytes=0-0" },
  });
  if (probe.status >= 300 && probe.status < 400) {
    const target = probe.headers.Location;
    if (typeof target !== "string" || !/^https:\/\/[^\s/]+\//i.test(target)) throw new Error("Invalid video download location");
    return { url: target, method: "GET", credentialless: true };
  }
  return { url, method: ctx.clientRequest.method, headers: { Authorization: "Bearer " + ctx.apiKey } };
}

export const protocols = {
  openai_video: {
    decodeRequest,
    render(ctx, task) {
      const status = { SUCCESS: "completed", FAILURE: "failed", IN_PROGRESS: "in_progress" }[task.status] || "queued";
      const output = {
        id: task.task_id,
        object: "video",
        model: task.properties?.origin_model_name || ctx.model,
        status,
        progress: Number(String(task.progress || "0").replace("%", "")),
        created_at: task.created_at,
      };
      if (status === "completed" && task.updated_at) output.completed_at = task.updated_at;
      if (status === "failed") output.error = { code: "video_generation_failed", message: task.fail_reason || "Video generation failed" };
      if (task.data?.seconds !== undefined) output.seconds = task.data.seconds;
      if (task.data?.size) output.size = task.data.size;
      return output;
    },
  },
};
