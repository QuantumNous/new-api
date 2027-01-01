import { getUserTaskLogs } from '@/features/usage-logs/api'
import type { TaskLog } from '@/features/usage-logs/types'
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
import { api } from '@/lib/api'

const platform = 'ctmoai-seedance'
export type MediaKind = 'images' | 'videos' | 'audios'
export type Media = { kind: MediaKind; url: string; name: string }
export type VideoModel = {
  id: string
  group: string
  durations_seconds: number[]
  ratios: string[]
  resolutions: string[] | null
  max_images: number
  max_videos: number
  max_audios: number
  max_video_duration_seconds: number
  quotes: Record<string, Record<number, number>>
}
export type Session = { id: string; title: string; tasks: string[] }
export function loadSessions(key: string): Session[] {
  try {
    const list: unknown = JSON.parse(localStorage.getItem(key) || '[]')
    if (Array.isArray(list)) {
      return list.filter(
        (s) =>
          typeof s?.id === 'string' &&
          typeof s.title === 'string' &&
          Array.isArray(s.tasks) &&
          s.tasks.every((id: unknown) => typeof id === 'string')
      )
    }
  } catch {
    return []
  }
  return []
}
export async function getVideoModels(): Promise<VideoModel[]> {
  const { data } = await api.get('/pg/video/models')
  if (!data.success || !Array.isArray(data.data)) throw new Error(data.message)
  return data.data
}
export async function getVideos(page: number, taskId?: string) {
  const { data, success, message } = await getUserTaskLogs({
    platform,
    task_id: taskId,
    p: page,
    page_size: 8,
  })
  if (!success || !data) throw new Error(message)
  return { tasks: data.items as TaskLog[], total: data.total }
}
export async function uploadMedia(
  model: VideoModel,
  file: File,
  kind: MediaKind
): Promise<Media> {
  const form = new FormData()
  form.append('type', kind)
  form.append('file', file)
  const { data } = await api.post('/pg/video/upload', form, {
    params: { group: model.group, model: model.id },
    singleUseAuthorization: true,
  })
  if (!data.success || !data.data?.url) throw new Error(data.message)
  return { kind, url: data.data.url, name: file.name }
}
export async function createVideo(
  group: string,
  payload: Record<string, unknown>
): Promise<string> {
  const { data } = await api.post(`/pg/tasks/${platform}`, payload, {
    params: { group },
    singleUseAuthorization: true,
  })
  if (!data.task_id) throw new Error(data.message || data.error?.message)
  return data.task_id
}
export function videoPayload(
  model: string,
  prompt: string,
  seconds: number,
  ratio: string,
  resolution: string,
  media: Media[]
) {
  const body: Record<string, unknown> = {
    model,
    prompt: prompt.trim(),
    seconds,
    aspect_ratio: ratio,
  }
  if (resolution) body.resolution = resolution
  for (const kind of ['images', 'videos', 'audios']) {
    const urls = media.filter((m) => m.kind === kind).map((m) => m.url)
    if (urls.length) body[kind] = urls
  }
  return body
}
