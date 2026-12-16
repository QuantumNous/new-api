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
import { useQuery } from '@tanstack/react-query'
import {
  Clapperboard,
  Film,
  History,
  Layers,
  Loader2,
  PanelLeftClose,
  Paperclip,
  Plus,
  RefreshCw,
  Send,
  Sparkles,
  Video,
  X,
} from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { TaskArtifacts } from '@/features/usage-logs/components/task-artifacts'
import type { TaskLog } from '@/features/usage-logs/types'
import { getSelf } from '@/lib/api'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  createVideo,
  getVideoModels,
  getVideos,
  loadSessions,
  uploadMedia,
  videoPayload,
  type Media,
  type MediaKind,
  type Session,
  type VideoModel,
} from './api'

const active = (task: TaskLog) =>
  [
    'NOT_START',
    'SUBMITTED',
    'IN_PROGRESS',
    'QUEUED',
    'RUNNING',
    'PENDING',
  ].includes(task.status)

function VideoResult({ task }: { task: TaskLog }) {
  const { t } = useTranslation()
  const busy = active(task)
  const [show, setShow] = useState(false)
  return (
    <article className='mx-auto w-full max-w-3xl space-y-3 border-b py-5 last:border-none'>
      <div className='text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs'>
        <span className='text-foreground font-semibold'>
          {task.properties?.origin_model_name || task.platform}
        </span>
        <time>{new Date(task.submit_time * 1000).toLocaleString()}</time>
        <span className='ml-auto'>
          {task.status !== 'FAILURE' && formatQuotaWithCurrency(task.quota)}
        </span>
      </div>
      {task.properties?.input && (
        <p className='line-clamp-4 text-sm break-words whitespace-pre-wrap'>
          {task.properties.input}
        </p>
      )}
      {busy && (
        <div className='flex items-center gap-2 text-sm text-sky-600 dark:text-sky-400'>
          <Loader2 className='size-4 animate-spin' />
          {t('Generating video')} {task.progress}
        </div>
      )}
      {task.status === 'SUCCESS' &&
        (show ? (
          <TaskArtifacts taskId={task.task_id} enabled />
        ) : (
          <Button variant='outline' onClick={() => setShow(true)}>
            <Film />
            {t('Preview and download')}
          </Button>
        ))}
      {!busy && task.status !== 'SUCCESS' && (
        <p className='text-destructive text-sm break-words'>
          {task.fail_reason || task.status}
        </p>
      )}
      <p
        className='text-muted-foreground truncate font-mono text-xs'
        title={task.task_id}
      >
        {task.task_id}
      </p>
    </article>
  )
}

function Results({
  ids,
  userId,
  page,
  setPage,
}: {
  ids?: string[]
  userId: number
  page: number
  setPage: (n: number) => void
}) {
  const { t } = useTranslation()
  const visible = ids?.slice((page - 1) * 8, page * 8)
  const results = useQuery({
    queryKey: ['studio-tasks', userId, visible, page],
    queryFn: async () => {
      if (!visible) return getVideos(page)
      const rows = await Promise.all(visible.map((id) => getVideos(1, id)))
      return { tasks: rows.flatMap((r) => r.tasks), total: ids?.length || 0 }
    },
    retry: false,
    refetchInterval: (q) => (q.state.data?.tasks.some(active) ? 5000 : false),
  })
  if (results.isPending) {
    return <Loader2 className='m-auto size-6 animate-spin' />
  }
  const rows = results.data?.tasks || []
  return (
    <div className='px-4 md:px-8'>
      {results.isError && (
        <p role='alert' className='text-destructive pt-6 text-center'>
          {t('Failed to load tasks')}
        </p>
      )}
      {!rows.length && !results.isError && (
        <p className='text-muted-foreground pt-12 text-center'>
          {t('No tasks yet')}
        </p>
      )}
      {rows.map((task) => (
        <VideoResult key={task.task_id} task={task} />
      ))}
      <div className='flex justify-center gap-3 py-4'>
        {page > 1 && (
          <Button variant='outline' onClick={() => setPage(page - 1)}>
            {t('Previous')}
          </Button>
        )}
        <Button
          variant='ghost'
          onClick={() => void results.refetch()}
          disabled={results.isFetching}
        >
          <RefreshCw />
          {t('Refresh')}
        </Button>
        {(results.data?.total || 0) > page * 8 && (
          <Button variant='outline' onClick={() => setPage(page + 1)}>
            {t('Next')}
          </Button>
        )}
      </div>
    </div>
  )
}

function Choice({
  label,
  values,
  value,
  onChange,
  format = (v) => v,
}: {
  label: string
  values: string[]
  value: string
  onChange: (v: string) => void
  format?: (v: string) => string
}) {
  return (
    <select
      aria-label={label}
      title={label}
      className='bg-background dark:bg-muted h-9 max-w-full min-w-0 cursor-pointer rounded-lg border px-2 text-xs font-medium outline-none focus-visible:ring-2 focus-visible:ring-sky-500'
      value={value}
      onChange={(e) => onChange(e.target.value)}
    >
      {values.map((v) => (
        <option key={v} value={v}>
          {format(v)}
        </option>
      ))}
    </select>
  )
}

export function VideoCreation() {
  const userId = useAuthStore((s) => s.auth.user?.id)
  return userId ? <Studio key={userId} userId={userId} /> : null
}
function Studio({ userId }: { userId: number }) {
  const { t } = useTranslation()
  const key = `video-studio:${userId}`
  const [sessions, setSessions] = useState(() => loadSessions(key))
  const [current, setCurrent] = useState('')
  const [sidebar, setSidebar] = useState(() => window.innerWidth >= 1024)
  const [page, setPage] = useState(1)
  const [prompt, setPrompt] = useState('')
  const [group, setGroup] = useState('')
  const [name, setName] = useState('')
  const [size, setSize] = useState('')
  const [ratio, setRatio] = useState('16:9')
  const [duration, setDuration] = useState(5)
  const [count, setCount] = useState(1)
  const [busy, setBusy] = useState(false)
  const [reference, setReference] = useState(false)
  const [media, setMedia] = useState<Media[]>([])
  const [errors, setErrors] = useState<string[]>([])
  const editor = useRef<HTMLTextAreaElement>(null)
  const upload = useRef<HTMLInputElement>(null)
  const session = sessions.find((s) => s.id === current)
  const models = useQuery({
    queryKey: ['video-models', userId],
    queryFn: getVideoModels,
    staleTime: 60000,
    retry: false,
    refetchOnWindowFocus: false,
  })
  const wallet = useQuery({
    queryKey: ['video-wallet', userId],
    queryFn: async () => (await getSelf()).data?.quota as number,
    staleTime: 15000,
  })
  const options = models.data || []
  const groups = [...new Set(options.map((o) => o.group))]
  const available = options.filter(
    (o) => o.group === (groups.includes(group) ? group : groups[0])
  )
  const model = available.find((o) => o.id === name) || available[0]
  const resolutions = model?.resolutions || []
  const resolution = resolutions.includes(size) ? size : resolutions[0] || ''
  const aspect = model?.ratios.includes(ratio) ? ratio : model?.ratios[0] || ''
  const seconds = model?.durations_seconds.includes(duration)
    ? duration
    : model?.durations_seconds[0] || 0
  const quote = model?.quotes[resolution]?.[seconds]
  const supportsMedia = !!(
    model?.max_images ||
    model?.max_videos ||
    model?.max_audios
  )
  const selectedMedia = reference && supportsMedia ? media : []
  const canSubmit =
    model &&
    !busy &&
    quote != null &&
    (reference ? selectedMedia.length > 0 : !!prompt.trim())
  function navigate(id: string) {
    setCurrent(id)
    setPage(1)
    setErrors([])
    if (window.innerWidth < 1024) setSidebar(false)
    if (!id) {
      setMedia([])
      setPrompt('')
      setReference(false)
      editor.current?.focus()
    }
  }
  function changeModel(next?: VideoModel) {
    if (!next) return
    setGroup(next.group)
    setName(next.id)
    setMedia([])
    setReference(false)
    setErrors([])
  }
  async function attach(files: File[]) {
    if (!model || busy || !files.length) return
    setBusy(true)
    setErrors([])
    const next = [...media]
    try {
      for (const file of files) {
        let kind: MediaKind = 'audios'
        if (file.type.startsWith('image/')) kind = 'images'
        if (file.type.startsWith('video/')) kind = 'videos'
        const limit = {
          images: model.max_images,
          videos: model.max_videos,
          audios: model.max_audios,
        }[kind]
        if (next.filter((m) => m.kind === kind).length >= limit) {
          throw new Error(t('Media limit reached'))
        }
        if (file.size > 32 * 1024 * 1024) {
          throw new Error(t('Maximum file size: 32 MB'))
        }
        if (kind === 'videos' && model.max_video_duration_seconds > 0) {
          const video = document.createElement('video')
          const url = URL.createObjectURL(file)
          try {
            const length = await new Promise<number>((resolve, reject) => {
              video.addEventListener(
                'loadedmetadata',
                () => resolve(video.duration),
                { once: true }
              )
              video.addEventListener(
                'error',
                () => reject(new Error(t('Invalid video'))),
                { once: true }
              )
              video.src = url
            })
            if (length > model.max_video_duration_seconds) {
              throw new Error(t('Reference video is too long'))
            }
          } finally {
            URL.revokeObjectURL(url)
          }
        }
        next.push(await uploadMedia(model, file, kind))
        setMedia([...next])
      }
    } catch (e) {
      setErrors([(e instanceof Error && e.message) || t('Media upload failed')])
    } finally {
      setBusy(false)
    }
  }
  async function generate() {
    if (!canSubmit || !model) return
    setBusy(true)
    setErrors([])
    const payload = videoPayload(
      model.id,
      prompt,
      seconds,
      aspect,
      resolution,
      selectedMedia
    )
    const draft: Session = session || {
      id: crypto.randomUUID(),
      title: prompt.trim().slice(0, 36) || model.id,
      tasks: [],
    }
    const accepted: string[] = []
    try {
      for (let i = 0; i < count; i++) {
        const id = await createVideo(model.group, payload)
        accepted.unshift(id)
        const next = [
          { ...draft, tasks: [...accepted, ...draft.tasks] },
          ...sessions.filter((s) => s.id !== draft.id),
        ].slice(0, 50)
        setSessions(next)
        setPage(1)
        setCurrent(draft.id)
        try {
          localStorage.setItem(key, JSON.stringify(next))
        } catch {
          toast.warning(t('Session could not be saved'))
        }
      }
      setPrompt('')
      setMedia([])
      setReference(false)
    } catch (e) {
      setErrors([
        `${t('Submitted {{done}} of {{total}}', {
          done: accepted.length,
          total: count,
        })} · ${
          (e instanceof Error && e.message) ||
          t('Check all tasks before retrying')
        }`,
      ])
    } finally {
      setBusy(false)
      void wallet.refetch()
    }
  }
  let emptyTitle = t('Start a new creation')
  if (!model) emptyTitle = t('No video models available')
  if (models.isError) emptyTitle = t('Failed to load video models')
  if (models.isPending) emptyTitle = t('Loading...')
  const start = (
    <Button
      disabled={busy}
      variant='outline'
      size='sm'
      onClick={() => navigate('')}
    >
      <Plus />
      {t('New session')}
    </Button>
  )
  return (
    <main
      id='main'
      className='bg-background relative flex h-full min-h-0 w-full overflow-hidden'
    >
      {sidebar && (
        <>
          <button
            type='button'
            aria-label={t('Close')}
            onClick={() => setSidebar(false)}
            className='absolute inset-0 z-10 bg-black/25 lg:hidden'
          />
          <aside className='bg-sidebar absolute inset-y-0 left-0 z-20 flex w-64 shrink-0 flex-col gap-4 border-r p-4 lg:static lg:w-56 xl:w-64'>
            <div className='flex items-center justify-between gap-2 [&>button:first-child]:flex-1'>
              {start}
              <Button
                variant='ghost'
                size='icon'
                aria-label={t('Close')}
                onClick={() => setSidebar(false)}
              >
                <PanelLeftClose />
              </Button>
            </div>
            <div className='text-muted-foreground flex items-center justify-between text-xs'>
              {t('Recent sessions')}
              <Button
                variant={current === 'all' ? 'secondary' : 'ghost'}
                size='sm'
                onClick={() => navigate('all')}
              >
                <History />
                {t('All tasks')}
              </Button>
            </div>
            <div className='flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto'>
              {sessions.length === 0 && (
                <div className='text-muted-foreground mt-16 text-center text-sm'>
                  <Video className='mx-auto mb-2 size-5' />
                  {t('No sessions')}
                </div>
              )}
              {sessions.map((s) => (
                <button
                  type='button'
                  key={s.id}
                  className={cn(
                    'truncate rounded-lg px-3 py-2 text-left text-sm hover:bg-muted',
                    current === s.id && 'bg-accent'
                  )}
                  onClick={() => navigate(s.id)}
                >
                  {s.title}
                </button>
              ))}
            </div>
          </aside>
        </>
      )}
      <div className='flex min-w-0 flex-1 flex-col'>
        <header className='flex shrink-0 items-center gap-2 border-b px-3 py-3 md:gap-3 md:px-6 md:py-4'>
          {!sidebar && (
            <Button
              variant='ghost'
              size='icon'
              aria-label={t('Recent sessions')}
              onClick={() => setSidebar(true)}
            >
              <History />
            </Button>
          )}
          <Clapperboard className='hidden size-6 text-sky-500 sm:block' />
          <h1 className='shrink-0 text-base font-semibold md:text-lg'>
            {t('Video creation')}
          </h1>
          {options.length > 0 && (
            <span className='hidden rounded-full bg-emerald-50 px-2.5 py-1 text-xs font-medium text-emerald-700 sm:block dark:bg-emerald-950 dark:text-emerald-300'>
              {t('{{groups}} groups · {{models}} models', {
                groups: groups.length,
                models: new Set(options.map((o) => o.id)).size,
              })}
            </span>
          )}
          <div className='ml-auto'>{start}</div>
        </header>
        <section
          className='flex min-h-0 flex-1 flex-col overflow-y-auto'
          key={`${current}:${page}`}
        >
          {current ? (
            <Results
              userId={userId}
              ids={session?.tasks}
              page={page}
              setPage={setPage}
            />
          ) : (
            <div className='m-auto flex flex-col items-center gap-4 p-4 text-center'>
              <Sparkles
                className='text-muted-foreground size-11'
                strokeWidth={1.6}
              />
              <h2 className='text-lg font-semibold'>{emptyTitle}</h2>
              {!models.isPending &&
                (model ? (
                  <Button
                    variant='outline'
                    onClick={() => editor.current?.focus()}
                  >
                    <Plus />
                    {t('New creation')}
                  </Button>
                ) : (
                  <Button
                    variant='outline'
                    onClick={() => void models.refetch()}
                  >
                    <RefreshCw />
                    {t('Retry')}
                  </Button>
                ))}
            </div>
          )}
        </section>
        <div className='max-h-[65%] shrink-0 overflow-y-auto border-t p-2 md:p-4'>
          <fieldset
            disabled={busy}
            className='bg-card min-w-0 space-y-3 rounded-lg border border-sky-500/40 p-3 focus-within:border-sky-500 md:p-4'
          >
            <div className='flex flex-wrap items-center gap-1'>
              <Button
                variant={!reference ? 'secondary' : 'ghost'}
                aria-pressed={!reference}
                size='sm'
                onClick={() => setReference(false)}
                className={!reference ? 'text-sky-600 dark:text-sky-400' : ''}
              >
                <Video />
                {t('Text to video')}
              </Button>
              {supportsMedia && (
                <Button
                  variant={reference ? 'secondary' : 'ghost'}
                  aria-pressed={reference}
                  size='sm'
                  className={reference ? 'text-sky-600 dark:text-sky-400' : ''}
                  onClick={() => setReference(true)}
                >
                  <Layers />
                  {t('Reference media')}
                </Button>
              )}
              <Button
                variant='ghost'
                size='icon'
                className='ml-auto'
                title={t('Refresh models')}
                aria-label={t('Refresh models')}
                disabled={models.isFetching}
                onClick={() => void models.refetch()}
              >
                <RefreshCw
                  className={cn(models.isFetching && 'animate-spin')}
                />
              </Button>
            </div>
            {reference && supportsMedia && (
              <div className='flex flex-wrap items-center gap-2'>
                <input
                  ref={upload}
                  hidden
                  type='file'
                  multiple
                  accept={[
                    model.max_images ? 'image/jpeg,image/png,image/webp' : '',
                    model.max_videos ? 'video/mp4,video/webm' : '',
                    model.max_audios ? 'audio/mpeg,audio/wav,audio/ogg' : '',
                  ]
                    .filter(Boolean)
                    .join(',')}
                  onChange={(e) => {
                    void attach([...(e.target.files || [])])
                    e.target.value = ''
                  }}
                />
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => upload.current?.click()}
                >
                  <Paperclip />
                  {t('Upload media')}
                </Button>
                {media.map((m, i) => (
                  <button
                    type='button'
                    className='bg-muted flex max-w-48 min-w-0 items-center gap-1 rounded-md px-2 py-1 text-xs'
                    key={m.url}
                    title={t('Remove')}
                    onClick={() => setMedia(media.filter((_, j) => j !== i))}
                  >
                    <span className='truncate'>{m.name}</span>
                    <X className='size-3 shrink-0' />
                  </button>
                ))}
              </div>
            )}
            <textarea
              ref={editor}
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              placeholder={t('Describe the scene, motion and camera angle…')}
              aria-label={t('Prompt')}
              maxLength={5000}
              rows={3}
              className='bg-muted/60 placeholder:text-muted-foreground block w-full resize-none rounded-md px-3 py-2 text-sm leading-6 outline-none'
            />
            {errors.map((error) => (
              <p
                role='alert'
                key={error}
                className='text-destructive text-sm break-words'
              >
                {error}
              </p>
            ))}
            <div className='flex flex-wrap items-end gap-2'>
              {model && (
                <div className='flex min-w-0 flex-1 basis-80 flex-wrap gap-1.5'>
                  <Choice
                    label={t('Group')}
                    value={model.group}
                    values={groups}
                    onChange={(g) =>
                      changeModel(options.find((o) => o.group === g))
                    }
                  />
                  <Choice
                    label={t('Model')}
                    value={model.id}
                    values={available.map((o) => o.id)}
                    onChange={(id) =>
                      changeModel(available.find((o) => o.id === id))
                    }
                  />
                  <Choice
                    label={t('Aspect ratio')}
                    value={aspect}
                    values={model.ratios}
                    onChange={setRatio}
                  />
                  {resolutions.length > 0 && (
                    <Choice
                      label={t('Resolution')}
                      value={resolution}
                      values={resolutions}
                      onChange={setSize}
                    />
                  )}
                  <Choice
                    label={t('Duration')}
                    value={String(seconds)}
                    values={model.durations_seconds.map(String)}
                    format={(v) => t('{{n}} seconds', { n: v })}
                    onChange={(v) => setDuration(Number(v))}
                  />
                  <Choice
                    label={t('Quantity')}
                    value={String(count)}
                    values={['1', '2', '3', '4']}
                    format={(v) => t('Generate × {{n}}', { n: v })}
                    onChange={(v) => setCount(Number(v))}
                  />
                </div>
              )}
              <div className='ml-auto flex items-center gap-3'>
                <div
                  className='text-muted-foreground text-right text-xs'
                  aria-live='polite'
                >
                  {model && (
                    <div className='text-foreground font-semibold'>
                      {quote == null
                        ? t('Price unavailable')
                        : `${t('Estimated cost')} ${formatQuotaWithCurrency(
                            quote * count
                          )}`}
                    </div>
                  )}
                  <div>
                    {t('Balance')} {formatQuotaWithCurrency(wallet.data)} ·{' '}
                    {prompt.length}/5000
                  </div>
                </div>
                <Button
                  aria-label={t('Generate video')}
                  title={t('Generate video')}
                  size='icon'
                  className='size-10 bg-sky-600 text-white hover:bg-sky-700'
                  disabled={!canSubmit}
                  onClick={() => void generate()}
                >
                  {busy ? <Loader2 className='animate-spin' /> : <Send />}
                </Button>
              </div>
            </div>
          </fieldset>
        </div>
      </div>
    </main>
  )
}
