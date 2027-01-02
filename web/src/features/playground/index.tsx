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
import { useEffect } from 'react'

import { PlaygroundChat } from './components/chat/playground-chat'
import { PlaygroundInput } from './components/input/playground-input'
import { PLAYGROUND_MODES } from './constants'
import {
  useChatHandler,
  useImageHandler,
  useModelImageSizes,
  usePlaygroundConversation,
  usePlaygroundOptions,
  usePlaygroundState,
} from './hooks'
import { resolveImageSizeForModel } from './lib'

export function Playground() {
  const {
    config,
    parameterEnabled,
    messages,
    isLoadingMessages,
    models,
    groups,
    updateMessages,
    setModels,
    setGroups,
    updateConfig,
    updateParameterEnabled,
    clearMessages,
  } = usePlaygroundState()

  // Kept here (not inside the parameter panel) so an invalid stored size is
  // normalized even while the panel is closed. Idempotent: once the size is
  // one the model publishes, the resolved value equals the stored one.
  const imageSizes = useModelImageSizes(config.model)

  useEffect(() => {
    if (config.mode !== PLAYGROUND_MODES.IMAGE) return
    if (!imageSizes?.length) return

    const resolvedSize = resolveImageSizeForModel(config.size, imageSizes)
    if (resolvedSize === config.size) return

    updateConfig('size', resolvedSize)
  }, [config.mode, config.size, imageSizes, updateConfig])

  const {
    sendChat,
    stopGeneration: stopChatGeneration,
    isGenerating: isChatGenerating,
  } = useChatHandler({
    config,
    parameterEnabled,
    onMessageUpdate: updateMessages,
  })

  const {
    sendImage,
    stopGeneration: stopImageGeneration,
    isGenerating: isImageGenerating,
  } = useImageHandler({
    config,
    onMessageUpdate: updateMessages,
  })

  const isImageMode = config.mode === PLAYGROUND_MODES.IMAGE
  const send = isImageMode ? sendImage : sendChat
  const stopGeneration = isImageMode ? stopImageGeneration : stopChatGeneration
  const isGenerating = isImageMode ? isImageGenerating : isChatGenerating

  const {
    editingMessageKey,
    handleSendMessage,
    handleRegenerateMessage,
    handleEditMessage,
    handleEditOpenChange,
    applyEdit,
    handleDeleteMessage,
    handleGeneratedImageExpired,
  } = usePlaygroundConversation({
    messages,
    updateMessages,
    sendChat: send,
  })

  const handleClearMessages = () => {
    handleEditOpenChange(false)
    clearMessages()
  }

  const { isLoadingModels } = usePlaygroundOptions({
    currentGroup: config.group,
    currentModel: config.model,
    currentMode: config.mode,
    setGroups,
    setModels,
    updateConfig,
  })

  return (
    <div className='relative flex size-full min-h-0 flex-col overflow-hidden'>
      {/* Full-width scroll container: scrolling works even over side whitespace */}
      <div className='flex min-h-0 flex-1 flex-col overflow-hidden'>
        <PlaygroundChat
          messages={messages}
          isLoadingMessages={isLoadingMessages}
          onRegenerateMessage={handleRegenerateMessage}
          onEditMessage={handleEditMessage}
          onDeleteMessage={handleDeleteMessage}
          onGeneratedImageExpired={handleGeneratedImageExpired}
          onSelectPrompt={isImageMode ? undefined : handleSendMessage}
          isGenerating={isGenerating}
          editingKey={editingMessageKey}
          onCancelEdit={handleEditOpenChange}
          onSaveEdit={(newContent) => applyEdit(newContent, false)}
          onSaveEditAndSubmit={(newContent) => applyEdit(newContent, true)}
        />
      </div>

      {/* Input area: center content and constrain to the same container width */}
      <div className='mx-auto w-full max-w-4xl'>
        <PlaygroundInput
          config={config}
          disabled={isGenerating}
          groups={groups}
          groupValue={config.group}
          isGenerating={isGenerating}
          isModelLoading={isLoadingModels}
          modelValue={config.model}
          models={models}
          onGroupChange={(value) => updateConfig('group', value)}
          onConfigChange={updateConfig}
          onClearMessages={handleClearMessages}
          onModelChange={(value) => updateConfig('model', value)}
          onParameterEnabledChange={updateParameterEnabled}
          onStop={stopGeneration}
          onSubmit={handleSendMessage}
          parameterEnabled={parameterEnabled}
          hasMessages={messages.length > 0}
        />
      </div>
    </div>
  )
}
