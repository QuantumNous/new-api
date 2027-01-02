/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
// Message types
export type MessageRole = 'user' | 'assistant' | 'system'

export type MessageStatus = 'loading' | 'streaming' | 'complete' | 'error'

export type PlaygroundMessageLayoutMode = 'alternating' | 'left'

export type PlaygroundMode = 'chat' | 'image'

/**
 * 生图结果。远程 http(s) 链接随消息写入 localStorage，渲染时由浏览器实时下载；
 * data URL（b64_json 响应）体积过大，只在内存里，刷新后按过期处理。
 */
export interface GeneratedImage {
  id: string
  url: string
  /** 请求时的输出尺寸 "WxH"；瓦片据此在图片下载完成前就按真实比例占位 */
  size?: string
  revisedPrompt?: string
  /** 链接已失效（加载失败）：落盘后不再重复请求，瓦片直接显示过期态 */
  expired?: boolean
}

export interface MessageVersion {
  id: string
  content: string
}

export interface MessageImage {
  id: string
  name?: string
  mediaType?: string
  /** data URL (data:image/...;base64,...) —— 只驻留内存，不写 localStorage */
  dataUrl: string
  /** 小尺寸预览 data URL；气泡渲染用它，避免解码整张原图 */
  previewUrl?: string
}

export interface Message {
  key: string
  from: MessageRole
  versions: MessageVersion[]
  images?: MessageImage[]
  createdAt?: number
  startedAt?: number
  completedAt?: number
  durationMs?: number
  sources?: { href: string; title: string }[]
  reasoning?: {
    content: string
    duration: number
    startedAt?: number
    completedAt?: number
    durationMs?: number
  }
  isReasoningStreaming?: boolean
  isReasoningComplete?: boolean
  isContentComplete?: boolean
  status?: MessageStatus
  errorCode?: string | null
  /** 生图结果；远程链接随消息落盘，渲染时实时下载 */
  generatedImages?: GeneratedImage[]
  /** 本次生图请求的张数，用于骨架占位与刷新后的过期提示 */
  imageCount?: number
}

// API payload types
export interface ChatCompletionMessage {
  role: MessageRole
  content: string | ContentPart[]
}

export interface ContentPart {
  type: 'text' | 'image_url'
  text?: string
  image_url?: {
    url: string
  }
}

export interface ChatCompletionRequest {
  model: string
  group?: string
  messages: ChatCompletionMessage[]
  stream: boolean
  temperature?: number
  top_p?: number
  max_tokens?: number
  frequency_penalty?: number
  presence_penalty?: number
  seed?: number
}

export interface ChatCompletionChunk {
  id: string
  object: string
  created: number
  model: string
  choices: Array<{
    index: number
    delta: {
      role?: MessageRole
      content?: string
      reasoning_content?: string | null
      reasoning?: string | null
    }
    finish_reason: string | null
  }>
}

export interface ChatCompletionResponse {
  id: string
  object: string
  created: number
  model: string
  choices: Array<{
    index: number
    message: {
      role: MessageRole
      content: string
      reasoning_content?: string | null
      reasoning?: string | null
    }
    finish_reason: string
  }>
  usage?: {
    prompt_tokens: number
    completion_tokens: number
    total_tokens: number
  }
}

// Configuration types
export interface PlaygroundConfig {
  model: string
  group: string
  temperature: number
  top_p: number
  max_tokens: number
  frequency_penalty: number
  presence_penalty: number
  seed: number | null
  /** Image-mode seed; kept separate so chat seed never leaks into image requests. */
  image_seed: number | null
  stream: boolean
  mode: PlaygroundMode
  size: string
  n: number
  negative_prompt: string
  prompt_extend: boolean
  watermark: boolean
}

// Image generation payload types
export interface ImageGenerationRequest {
  model: string
  group?: string
  prompt: string
  n?: number
  size?: string
  seed?: number
  negative_prompt?: string
  prompt_extend?: boolean
  watermark?: boolean
}

export interface ImageGenerationResponse {
  created?: number
  data?: Array<{
    url?: string
    b64_json?: string
    revised_prompt?: string
  }>
  usage?: Record<string, unknown>
}

export interface ParameterEnabled {
  temperature: boolean
  top_p: boolean
  max_tokens: boolean
  frequency_penalty: boolean
  presence_penalty: boolean
  seed: boolean
}

// Model and group options
export interface ModelOption {
  label: string
  value: string
}

export interface GroupOption {
  label: string
  value: string
  ratio: number | string
  desc?: string
}
