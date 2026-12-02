// UCloud ModelVerse video generation (doubao-seedance-2-5-260628).
//
// Vendor wire: POST /v1/tasks/submit returns {output: {task_id}}, and
// GET /v1/tasks/status?task_id= polls Pending/Running/Success/Failure/Expired
// with the result URLs and usage in the Success reply. The vendor also offers
// GET /v1/tasks/cancel, which the plugin system has no route type for; the
// gateway polls to a terminal status instead.
//
// The vendor paths live under the gateway's reserved /v1/tasks namespace and
// cannot be declared as native routes, so this plugin is protocol-only: it
// serves the host openai_video and openai_responses surfaces and addresses the
// vendor directly. ModelVerse hosts its API in several regions; baseUrl
// prefills the China endpoint on Task Plugin (61) channels and administrators
// may point a channel at any region host.

export const meta = {
  apiVersion: 1,
  key: "ucloud",
  name: "UCloud ModelVerse",
  description: {
    en: "UCloud ModelVerse Seedance video generation",
    zh: "UCloud 模型广场 Seedance 视频生成",
  },
  version: "1.2.0",
  author: { name: "UCloud" },
  models: ["doubao-seedance-2-5-260628"],
  fetchMode: "per_task",
  // Prefills the Base URL of Task Plugin (61) channels bound to this plugin.
  baseUrl: "https://api.modelverse.cn",
  usageSchema: {
    // Requested output duration in seconds; ModelVerse reports the billed
    // seconds back as usage.duration on completion.
    seconds: {
      type: "number",
      unit: "second",
      description: { en: "Video generation unit price", zh: "视频生成单价" },
    },
    // Upstream billing tokens (estimated at submit, actual on completion).
    tokens: {
      type: "number",
      unit: "token",
      description: { en: "Billing token unit price", zh: "计费 Token 单价" },
    },
    // Output video resolution; unit prices may vary by resolution tier.
    resolution: {
      enum: ["480p", "720p", "1080p", "4k"],
      enumLabels: {
        "480p": { en: "480p", zh: "480p" },
        "720p": { en: "720p", zh: "720p" },
        "1080p": { en: "1080p", zh: "1080p" },
        "4k": { en: "4k", zh: "4k" },
      },
      description: { en: "Output video resolution", zh: "输出视频分辨率" },
    },
    generate_audio: {
      type: "boolean",
      description: { en: "Whether audio is generated", zh: "是否生成音频" },
    },
  },
  // Tokens are estimated with the official Ark formula
  // seconds × width × height × 24 / 1024 at the tier's max-pixel 16:9 size,
  // so the submit-time reservation overestimates rather than underestimates.
  usageExamples: [
    { label: "720p · 5s · 无声", facts: { seconds: 5, tokens: Math.round(estimateTokens(5, "720p")), resolution: "720p", generate_audio: false } },
    { label: "1080p · 10s · 有声", facts: { seconds: 10, tokens: Math.round(estimateTokens(10, "1080p")), resolution: "1080p", generate_audio: true } },
  ],
  protocols: [
    { name: "openai_responses", supports: ["stream", "sync", "background"] },
    { name: "openai_video", models: ["doubao-seedance-2-5-260628"] },
  ],
};

function trimmed(value) {
  return String(value || "").trim();
}

function plainObject(value) {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function isHTTPURL(value) {
  return /^https?:\/\/\S+$/.test(trimmed(value));
}

// ModelVerse accepts Base64 images as data:image/<lowercase format>;base64,...
const IMAGE_DATA_URI = /^data:image\/[a-z0-9.+-]+;base64,[A-Za-z0-9+/]+={0,2}$/;

function validImageURL(value) {
  return typeof value === "string" && (isHTTPURL(value) || IMAGE_DATA_URI.test(trimmed(value)));
}

// A multipart upload travels as a host file placeholder inside the JSON body.
function validImageReference(value) {
  return validImageURL(value) || (plainObject(value) && typeof value.__fileRef === "string" && trimmed(value.__fileRef) !== "");
}

const RESOLUTIONS = ["480p", "720p", "1080p", "4k"];
const RATIOS = ["16:9", "4:3", "1:1", "3:4", "9:16", "21:9", "adaptive"];
const OMNI_TASK_TYPES = ["auto", "reference", "edit", "extend"];
// OpenAI-style WxH sizes accepted for size, mapped onto the vendor's ratios.
const SIZE_RATIOS = { "1280x720": "16:9", "720x1280": "9:16", "1792x1024": "16:9", "1024x1792": "9:16" };
const MIN_DURATION = 4;
const MAX_DURATION = 30;
const DEFAULT_DURATION = 5;
const DEFAULT_RESOLUTION = "720p";
const MAX_BUILT_IMAGES = 2;

// Max-pixel 16:9 dimensions per resolution tier, the official Ark token
// formula the vendor reports against.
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

// vendorContentItem normalizes one metadata.input.content entry to the exact
// ModelVerse content shape; the vendor rejects unknown members.
function vendorContentItem(item) {
  if (!plainObject(item)) throw new Error("metadata.input.content entries must be objects");
  const type = trimmed(item.type);
  if (type === "text") {
    if (typeof item.text !== "string" || !trimmed(item.text)) throw new Error("text content requires a non-empty text");
    return { type: "text", text: item.text };
  }
  if (type === "image_url") {
    const image = item.image_url;
    const url = plainObject(image) ? image.url : image;
    if (!validImageURL(url)) throw new Error("image_url content requires an HTTP(S) or data:image URL");
    const entry = { type: "image_url", image_url: { url: url } };
    if (item.role !== undefined) {
      const role = trimmed(item.role);
      if (!["first_frame", "last_frame", "reference_image"].includes(role)) {
        throw new Error("image_url role must be first_frame, last_frame or reference_image");
      }
      entry.role = role;
    }
    return entry;
  }
  if (type === "video_url" || type === "audio_url") {
    const reference = item[type];
    const url = plainObject(reference) ? reference.url : reference;
    if (!isHTTPURL(url)) throw new Error(type + " content requires an HTTP(S) URL");
    const entry = { type: type };
    entry[type] = { url: url };
    // The vendor requires the role on media references: reference_video for
    // video input, reference_audio for audio input. A missing or wrong role
    // otherwise surfaces as an opaque upstream 400.
    const role = type === "video_url" ? "reference_video" : "reference_audio";
    if (trimmed(item.role) !== role) throw new Error(type + " role must be " + role);
    entry.role = role;
    return entry;
  }
  if (type === "draft_task") throw new Error("draft_task content is not supported");
  throw new Error("content type must be text, image_url, video_url or audio_url");
}

// vendorParameters validates the parameters the vendor accepts and rejects the
// surfaces the gateway task system cannot honor (vendor callbacks). Sources
// merge in falling priority: built request fields, flat top-level fields,
// flat metadata keys, a top-level parameters object, then metadata.parameters.
// Unknown keys never reach the vendor, which rejects them.
function vendorParameters(req) {
  const parameters = {};
  const meta = plainObject(req.metadata) ? req.metadata : {};
  const nested = plainObject(meta.parameters) ? meta.parameters : {};
  const topLevel = plainObject(req.parameters) ? req.parameters : {};
  const pick = function (name) {
    if (req[name] !== undefined) return req[name];
    if (meta[name] !== undefined) return meta[name];
    if (topLevel[name] !== undefined) return topLevel[name];
    return nested[name];
  };

  const resolution = trimmed(req.resolution) || trimmed(meta.resolution) || trimmed(topLevel.resolution) || trimmed(nested.resolution);
  if (resolution) {
    if (!RESOLUTIONS.includes(resolution)) throw new Error("resolution must be 480p, 720p, 1080p or 4k");
    parameters.resolution = resolution;
  }

  const stated = pick("duration") !== undefined ? pick("duration") : pick("seconds");
  if (stated !== undefined) {
    const duration = typeof stated === "string" && trimmed(stated) !== "" ? Number(stated) : stated;
    if (duration === null || typeof duration !== "number" || !Number.isInteger(duration) || duration < MIN_DURATION || duration > MAX_DURATION) {
      throw new Error("duration must be an integer between " + MIN_DURATION + " and " + MAX_DURATION + " (seconds)");
    }
    parameters.duration = duration;
  }

  let ratio = trimmed(req.ratio) || trimmed(meta.ratio) || trimmed(topLevel.ratio) || trimmed(nested.ratio);
  if (ratio && !RATIOS.includes(ratio)) throw new Error("ratio must be " + RATIOS.join(", "));
  const size = trimmed(req.size);
  if (size) {
    const normalized = String(size).toLowerCase();
    if (RATIOS.includes(normalized)) ratio = normalized;
    else if (SIZE_RATIOS[normalized]) ratio = SIZE_RATIOS[normalized];
    else throw new Error("size must be a ratio (" + RATIOS.join(", ") + ") or a WxH size");
  }
  if (ratio) parameters.ratio = ratio;

  const draft = pick("draft");
  if (draft !== undefined) {
    if (typeof draft !== "boolean") throw new Error("draft must be a boolean");
    if (draft) {
      parameters.draft = true;
      // Draft previews render at 480p only; the vendor instructs callers to
      // set the resolution to 480p in draft mode.
      parameters.resolution = "480p";
    }
  }

  for (const name of ["generate_audio", "camera_fixed", "watermark", "return_last_frame"]) {
    const value = pick(name);
    if (value === undefined) continue;
    if (typeof value !== "boolean") throw new Error(name + " must be a boolean");
    parameters[name] = value;
  }

  const seed = pick("seed");
  if (seed !== undefined) {
    if (typeof seed !== "number" || !Number.isInteger(seed) || seed < 0 || seed > 2147483647) {
      throw new Error("seed must be an integer between 0 and 2147483647");
    }
    parameters.seed = seed;
  }

  const expires = pick("execution_expires_after");
  if (expires !== undefined) {
    if (typeof expires !== "number" || !Number.isInteger(expires) || expires < 3600 || expires > 259200) {
      throw new Error("execution_expires_after must be an integer between 3600 and 259200");
    }
    parameters.execution_expires_after = expires;
  }

  const taskType = pick("omni_reference_task_type");
  if (taskType !== undefined) {
    if (!OMNI_TASK_TYPES.includes(String(taskType))) {
      throw new Error("omni_reference_task_type must be auto, reference, edit or extend");
    }
    parameters.omni_reference_task_type = String(taskType);
  }

  const tools = pick("seedance_tools");
  if (tools !== undefined) {
    if (!Array.isArray(tools)) throw new Error("seedance_tools must be an array of {type: web_search}");
    parameters.seedance_tools = tools.map(function (tool) {
      if (!plainObject(tool) || String(tool.type) !== "web_search") throw new Error("seedance_tools must be an array of {type: web_search}");
      return { type: "web_search" };
    });
  }

  for (const source of [req, meta, topLevel, nested]) {
    if (source.callback_url !== undefined && source.callback_url !== null) {
      throw new Error("callback_url is not supported; query the task instead");
    }
  }

  return parameters;
}

// videoRequestBody validates one client request against the ModelVerse
// contract and returns the normalized {model, input, parameters} body. The
// vendor applies its own defaults for omitted parameters.
function videoRequestBody(req, model) {
  const request = req || {};
  const body = { model: model, input: { content: [] } };

  const prompt = trimmed(request.prompt);
  if (prompt) body.input.content.push({ type: "text", text: prompt });

  const images = [];
  if (request.images !== undefined) {
    if (!Array.isArray(request.images)) throw new Error("images must be an array of HTTP(S) or data:image URLs");
    for (const url of request.images) {
      if (!validImageReference(url)) throw new Error("images must contain HTTP(S) or data:image URLs");
      images.push(url);
    }
  }
  for (const alias of ["image", "input_reference"]) {
    if (request[alias] === undefined) continue;
    if (!validImageReference(request[alias])) throw new Error(alias + " must be an HTTP(S) or data:image URL");
    images.push(request[alias]);
  }
  if (images.length > MAX_BUILT_IMAGES) throw new Error("at most " + MAX_BUILT_IMAGES + " images across image fields (first_frame and last_frame)");
  for (let index = 0; index < images.length; index++) {
    const item = { type: "image_url", image_url: { url: images[index] } };
    item.role = images.length === MAX_BUILT_IMAGES ? (index === 0 ? "first_frame" : "last_frame") : "first_frame";
    body.input.content.push(item);
  }

  const meta = plainObject(request.metadata) ? request.metadata : {};
  // Vendor content passthrough: metadata.input.content or a top-level
  // ModelVerse-shaped input.content. The vendor rejects unknown members, so
  // every entry is normalized to the exact content shape.
  const vendorInputs = [];
  if (meta.input !== undefined) {
    if (!plainObject(meta.input)) throw new Error("metadata.input must be an object with content");
    vendorInputs.push(meta.input);
  }
  if (request.input !== undefined) {
    if (!plainObject(request.input)) throw new Error("input must be a string, an array or an object with content");
    vendorInputs.push(request.input);
  }
  for (const passthrough of vendorInputs) {
    if (!Array.isArray(passthrough.content)) throw new Error("input.content must be an array");
    for (const item of passthrough.content) body.input.content.push(vendorContentItem(item));
  }

  if (!body.input.content.length) throw new Error("prompt, an image or metadata.input.content is required");
  const parameters = vendorParameters(request);
  // For first-frame or first-last-frame generation the output ratio follows
  // the first-frame image and the vendor rejects an explicit ratio; a single
  // image without a role is a first frame, reference images keep the ratio.
  if (parameters.ratio && hasFirstFrameImage(body)) delete parameters.ratio;
  // A reference video makes the vendor follow the input video's ratio: task
  // types the model derives from the prompt (extension, editing) reject fixed
  // ratios with "ratio must be adaptive".
  if (parameters.ratio && hasVideoReference(body)) parameters.ratio = "adaptive";
  if (Object.keys(parameters).length) body.parameters = parameters;
  return body;
}

function hasVideoReference(body) {
  return (body.input.content || []).some(function (item) {
    return plainObject(item) && item.type === "video_url";
  });
}

function hasFirstFrameImage(body) {
  return (body.input.content || []).some(function (item) {
    if (!plainObject(item) || item.type !== "image_url") return false;
    const role = trimmed(item.role);
    return role === "" || role === "first_frame" || role === "last_frame";
  });
}

function hasReference(body) {
  return (body.input.content || []).some(function (item) {
    return item && typeof item === "object" && item.type !== "text";
  });
}

// mergeResponsesInput maps a Responses-style input (a string, or an array of
// text and image parts) onto the OpenAI video request fields when the client
// did not send prompt or images itself. Clients written against the gateway's
// Responses protocol often reuse that input shape on the video endpoint; a
// ModelVerse-shaped input object stays for the vendor passthrough below.
function mergeResponsesInput(req) {
  if (req.input === undefined) return;
  if (typeof req.input === "string") {
    if (!trimmed(req.prompt)) req.prompt = req.input;
    delete req.input;
    return;
  }
  if (!Array.isArray(req.input)) return;
  const parsed = responsesInput({ input: req.input });
  if (!trimmed(req.prompt)) req.prompt = parsed.prompt;
  if (parsed.images.length && req.images === undefined) req.images = parsed.images;
  delete req.input;
}

export function buildSubmitRequest(ctx) {
  const request = ctx.requestBody || {};
  const body = Object.assign({}, request, { model: ctx.upstreamModel || request.model });
  return {
    url: ctx.baseUrl + "/v1/tasks/submit",
    method: "POST",
    headers: { Authorization: "Bearer " + ctx.apiKey, "Content-Type": "application/json" },
    body: body,
    rewriteModel: body.model,
  };
}

export function parseSubmitResponse(ctx, resp) {
  const body = resp.body || {};
  const output = plainObject(body.output) ? body.output : {};
  const taskId = trimmed(output.task_id);
  if (!taskId) throw new Error("task_id is empty");
  return { taskId: taskId, taskData: body };
}

export function extractUsage(ctx) {
  const request = ctx.requestBody || {};
  const parameters = plainObject(request.parameters) ? request.parameters : {};
  let seconds = Number(parameters.duration);
  if (!Number.isInteger(seconds) || seconds < 1) seconds = DEFAULT_DURATION;
  seconds = Math.min(seconds, 3600);
  const resolution = RESOLUTIONS.includes(trimmed(parameters.resolution)) ? trimmed(parameters.resolution) : DEFAULT_RESOLUTION;
  if (ctx.usagePurpose === "billing_ratios") {
    // Legacy per-call pricing multiplies the price by every positive numeric
    // fact; seconds alone keeps the per-second charge without also
    // multiplying by the token estimate.
    return { seconds: seconds };
  }
  return {
    seconds: seconds,
    tokens: Math.round(estimateTokens(seconds, resolution)),
    resolution: resolution,
    generate_audio: parameters.generate_audio === true,
  };
}

export function extractUsageOnComplete(task, taskResult, body) {
  const output = body && plainObject(body.output) ? body.output : null;
  if (!output || output.task_status !== "Success") return {};
  const facts = {};
  const usage = plainObject(body.usage) ? body.usage : {};
  const seconds = Number(usage.duration);
  if (Number.isInteger(seconds) && seconds > 0) facts.seconds = Math.min(seconds, 3600);
  let tokens = Number(usage.completion_tokens);
  if (!Number.isFinite(tokens) || tokens <= 0) tokens = Number(usage.total_tokens);
  if (Number.isFinite(tokens) && tokens > 0) facts.tokens = Math.min(tokens, 2147483647);
  return facts;
}

export function buildQueryRequest(ctx) {
  return {
    url: ctx.baseUrl + "/v1/tasks/status?task_id=" + encodeURIComponent(ctx.taskId),
    method: "GET",
    headers: { Authorization: "Bearer " + ctx.apiKey },
  };
}

export function parseTaskResult(ctx, body) {
  const output = body && plainObject(body.output) ? body.output : {};
  const status = trimmed(output.task_status);
  if (status === "Pending") return { status: "QUEUED", progress: "10%" };
  if (status === "Running") return { status: "IN_PROGRESS", progress: "50%" };
  if (status === "Success") {
    const result = { status: "SUCCESS", progress: "100%" };
    const urls = (Array.isArray(output.urls) ? output.urls : []).filter(function (url) {
      return trimmed(url);
    });
    if (urls.length) result.url = urls[0];
    const usage = plainObject(body.usage) ? body.usage : {};
    const completionTokens = Number(usage.completion_tokens || 0);
    const totalTokens = Number(usage.total_tokens || 0);
    if (Number.isFinite(completionTokens) && completionTokens > 0) result.completionTokens = completionTokens;
    if (Number.isFinite(totalTokens) && totalTokens > 0) result.totalTokens = totalTokens;
    return result;
  }
  if (status === "Failure") return { status: "FAILURE", progress: "100%", reason: trimmed(output.error_message) || "task failed" };
  if (status === "Expired") return { status: "FAILURE", progress: "100%", reason: "task expired" };
  return { status: "UNKNOWN", reason: "unrecognized status: " + String(status || "") };
}

export function listArtifacts(task) {
  const data = task && plainObject(task.data) ? task.data : {};
  const output = plainObject(data.output) ? data.output : {};
  const urls = (Array.isArray(output.urls) ? output.urls : []).filter(function (url) {
    return trimmed(url);
  });
  if (task.status !== "SUCCESS" || !urls.length) return [];
  return [{ key: "video", type: "video" }];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  const data = ctx.data && plainObject(ctx.data) ? ctx.data : {};
  const output = plainObject(data.output) ? data.output : {};
  const urls = (Array.isArray(output.urls) ? output.urls : []).filter(function (url) {
    return trimmed(url);
  });
  const url = urls[0];
  if (!url) throw new Error("artifact_not_found");
  // The platform publishes finished videos on its CDN; the gateway proxies
  // the file without forwarding channel credentials.
  return { url: url, method: ctx.clientRequest.method, credentialless: true };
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

export const protocols = {
  openai_responses: {
    decodeRequest: function (ctx) {
      if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
      const req = ctx.body.value;
      if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("request body must be an object");
      if (req.input !== undefined && typeof req.input !== "string" && !Array.isArray(req.input)) throw new Error("input must be a string or array");
      if (req.images !== undefined && req.images !== null && !Array.isArray(req.images)) throw new Error("images must be an array");
      const input = responsesInput(req);
      const prompt = input.prompt || trimmed(req.prompt);
      const images = [];
      for (const image of [req.image, req.input_reference].concat(req.images || [], input.images)) {
        if (trimmed(image) && !images.includes(trimmed(image))) images.push(trimmed(image));
      }
      const merged = Object.assign({}, req, { prompt: prompt });
      delete merged.input;
      if (images.length) merged.images = images;
      if (merged.duration === undefined && merged.seconds !== undefined) merged.duration = merged.seconds;
      const requestBody = videoRequestBody(merged, ctx.model);
      return { kind: "submit", model: ctx.model, action: hasReference(requestBody) ? "image_to_video" : "text_to_video", requestBody: requestBody };
    },
    renderEvents: function (ctx, task, previousState) {
      const status = String(task.status || "UNKNOWN").toUpperCase();
      const value = Number(String(task.progress || "").replace("%", ""));
      const progress = Number.isFinite(value) && value >= 0 && value <= 100 ? value : null;
      const state = { status: status, progress: progress };
      if (status === "SUCCESS") {
        const text = responsesVideoText(ctx);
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
    renderFinal: function (ctx, _task) {
      return {
        output: [
          {
            type: "message",
            status: "completed",
            role: "assistant",
            content: [{ type: "output_text", text: responsesVideoText(ctx), annotations: [], logprobs: [] }],
          },
        ],
        metadata: { vendor: "ucloud" },
      };
    },
  },
};

const legacyRenderers = {
  openai_video: function (task) {
    const statuses = { NOT_START: "queued", SUBMITTED: "queued", QUEUED: "queued", IN_PROGRESS: "in_progress", SUCCESS: "completed", FAILURE: "failed" };
    const output = {
      id: task.task_id,
      object: "video",
      model: (task.properties || {}).origin_model_name || "",
      status: statuses[task.status] || "unknown",
      progress: Number(String(task.progress || "0").replace("%", "")),
      created_at: Number(task.created_at || 0),
    };
    const completedAt = Number(task.finished_at || task.updated_at || 0);
    if (completedAt > 0) output.completed_at = completedAt;
    if (task.status === "FAILURE") {
      output.error = { code: "video_generation_failed", message: "The video generation task failed." };
    }
    return output;
  },
};

protocols.openai_video = {
  decodeRequest: function (ctx) {
    if (!ctx.body || (ctx.body.kind !== "json" && ctx.body.kind !== "multipart")) throw new Error("JSON or multipart body required");
    if (ctx.body.kind === "json") {
      const value = ctx.body.value;
      if (!value || Array.isArray(value)) throw new Error("JSON object required");
      const req = Object.assign({}, value);
      mergeResponsesInput(req);
      const requestBody = videoRequestBody(req, ctx.model);
      return { kind: "submit", model: ctx.model, action: hasReference(requestBody) ? "image_to_video" : "text_to_video", requestBody: requestBody };
    }
    const fields = ctx.body.fields || {};
    const first = function (name) {
      const values = fields[name] || [];
      if (values.length > 1) throw new Error(name + " must be provided once");
      return values[0];
    };
    const req = {};
    for (const name of ["prompt", "duration", "seconds", "size", "resolution"]) {
      if (fields[name] !== undefined) req[name] = first(name);
    }
    if (req.duration !== undefined) req.duration = Number(req.duration);
    else if (req.seconds !== undefined) req.duration = Number(req.seconds);
    delete req.seconds;
    if (fields["images"] !== undefined) req.images = fields["images"].slice();
    if (fields["input_reference"] !== undefined) req.input_reference = first("input_reference");
    const inputReferenceFiles = (ctx.body.files || []).filter(function (file) {
      return file.field === "input_reference";
    });
    if ((ctx.body.files || []).length !== inputReferenceFiles.length) throw new Error("unexpected file field; only input_reference uploads are supported");
    if (inputReferenceFiles.length > 1) throw new Error("input_reference must be provided once");
    if (inputReferenceFiles.length) {
      if (req.input_reference !== undefined) throw new Error("input_reference must be provided once");
      req.input_reference = { __fileRef: inputReferenceFiles[0].ref, encoding: "dataUrl" };
    }
    if (fields["metadata"] !== undefined) {
      let parsed;
      try {
        parsed = JSON.parse(first("metadata"));
      } catch (e) {
        throw new Error("metadata must be a JSON object");
      }
      if (!plainObject(parsed)) throw new Error("metadata must be a JSON object");
      req.metadata = parsed;
    }
    const requestBody = videoRequestBody(req, ctx.model);
    return { kind: "submit", model: ctx.model, action: hasReference(requestBody) ? "image_to_video" : "text_to_video", requestBody: requestBody };
  },
  render: function (ctx, task) {
    if (task.data && typeof task.data === "object" && !Array.isArray(task.data)) {
      const data = Object.assign({}, task.data);
      const output = plainObject(data.output) ? data.output : {};
      const urls = (Array.isArray(output.urls) ? output.urls : []).filter(function (url) {
        return trimmed(url);
      });
      const url = urls[0];
      if (url) {
        // Clients that read a video link field (video_url / url) get the
        // finished file's CDN address.
        data.video_url = url;
        data.url = url;
      }
      return data;
    }
    return legacyRenderers.openai_video(task);
  },
};
