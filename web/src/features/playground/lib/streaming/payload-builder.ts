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
import type {
  ChatCompletionRequest,
  ImageGenerationRequest,
  Message,
  PlaygroundConfig,
  ParameterEnabled,
} from '../../types'
import { formatMessageForAPI, isValidMessage } from '../message/message-utils'
import { resolveImageSizeForModel } from '../parameters/playground-image-parameters'

/**
 * Build API request payload from messages and config
 */
export function buildChatCompletionPayload(
  messages: Message[],
  config: PlaygroundConfig,
  parameterEnabled: ParameterEnabled
): ChatCompletionRequest {
  // Filter and format valid messages
  const processedMessages = messages
    .filter(isValidMessage)
    .map(formatMessageForAPI)

  const payload: ChatCompletionRequest = {
    model: config.model,
    group: config.group,
    messages: processedMessages,
    stream: config.stream,
  }

  if (parameterEnabled.temperature) {
    payload.temperature = config.temperature
  }

  if (parameterEnabled.top_p) {
    payload.top_p = config.top_p
  }

  if (parameterEnabled.max_tokens) {
    payload.max_tokens = config.max_tokens
  }

  if (parameterEnabled.frequency_penalty) {
    payload.frequency_penalty = config.frequency_penalty
  }

  if (parameterEnabled.presence_penalty) {
    payload.presence_penalty = config.presence_penalty
  }

  if (parameterEnabled.seed && config.seed !== null) {
    payload.seed = config.seed
  }

  return payload
}

/**
 * Build an image generation payload.
 * model/group/prompt/n/size are always sent; optional fields are only sent
 * when they carry a non-default value so upstream whitelists stay happy.
 * When the model publishes its own sizes, the size is resolved against them
 * so a stored size the model does not offer is never sent (for example before
 * the config-normalizing effect has flushed).
 */
export function buildImageGenerationPayload(
  prompt: string,
  config: PlaygroundConfig,
  allowedSizes?: readonly string[]
): ImageGenerationRequest {
  const payload: ImageGenerationRequest = {
    model: config.model,
    group: config.group,
    prompt,
    n: config.n,
    size: resolveImageSizeForModel(config.size, allowedSizes),
  }

  if (config.image_seed !== null) {
    payload.seed = config.image_seed
  }

  const negativePrompt = config.negative_prompt.trim()
  if (negativePrompt) {
    payload.negative_prompt = negativePrompt
  }

  if (config.prompt_extend) {
    payload.prompt_extend = true
  }

  if (config.watermark) {
    payload.watermark = true
  }

  return payload
}
