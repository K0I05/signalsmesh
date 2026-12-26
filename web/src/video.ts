import { auth } from './api'

// Live video of a camera: fragmented MP4 that arrives for as long as the
// request is open, played through Media Source Extensions.

type Source = typeof MediaSource
// iPhones have ManagedMediaSource instead.
const mediaSource = (): Source | undefined =>
  (window as unknown as { ManagedMediaSource?: Source }).ManagedMediaSource ?? (window as { MediaSource?: Source }).MediaSource

export class VideoError extends Error {
  constructor(message: string, readonly final = false) {
    super(message)
  }
}

const BEHIND = 3 // seconds behind the camera at which to jump ahead
const KEEP = 20 // seconds that stay in memory
const SILENCE = 10_000

const until = (target: EventTarget, event: string, signal: AbortSignal) =>
  new Promise<void>((resolve, reject) => {
    if (signal.aborted) return reject(signal.reason)
    target.addEventListener(event, () => resolve(), { once: true, signal })
    signal.addEventListener('abort', () => reject(signal.reason), { once: true })
  })

// playLive shows a camera in a video element until signal aborts (which
// returns) or the video ends (which throws). onPlaying is called once there
// is a picture.
export async function playLive(video: HTMLVideoElement, device: string, signal: AbortSignal, onPlaying: () => void) {
  const Media = mediaSource()
  if (!Media) throw new VideoError('This browser cannot play live video.', true)
  const mine = new AbortController()
  const stop = () => mine.abort()
  signal.addEventListener('abort', stop, { once: true })
  let url = ''
  let quiet = 0
  try {
    const res = await fetch(`/api/v1/devices/${device}/video`, { headers: { Authorization: `Bearer ${auth.token}` }, signal: mine.signal })
    if (!res.ok || !res.body) {
      const body = await res.json().catch(() => ({}))
      throw new VideoError((body as { error?: string }).error ?? `The server answered ${res.status}.`, res.status === 403 || res.status === 404)
    }
    const type = res.headers.get('Content-Type') ?? ''
    if (!Media.isTypeSupported(type))
      throw new VideoError(
        type.includes('hvc1')
          ? 'This camera sends H.265 video, which this browser cannot play. Give it a stream in H.264 and name that one in liveProfile.'
          : `This browser cannot play the camera's video (${type}).`,
        true,
      )
    const media = new Media()
    url = URL.createObjectURL(media)
    video.disableRemotePlayback = true // ManagedMediaSource asks for this
    video.src = url
    await until(media, 'sourceopen', mine.signal)
    const buffer = media.addSourceBuffer(type)
    const settled = () => (buffer.updating ? until(buffer, 'updateend', mine.signal) : Promise.resolve())
    const reader = res.body.getReader()
    let playing = false
    const listen = () => {
      clearTimeout(quiet)
      quiet = window.setTimeout(stop, SILENCE)
    }
    for (;;) {
      listen()
      const { value, done } = await reader.read()
      if (done) throw new VideoError('The video stopped.')
      buffer.appendBuffer(value)
      await settled()
      if (video.error) throw new VideoError('The video could not be played.')
      const n = buffer.buffered.length
      if (!n) continue
      const from = buffer.buffered.start(n - 1)
      const end = buffer.buffered.end(n - 1)
      const behind = end - video.currentTime
      if (video.currentTime < from || behind > BEHIND) video.currentTime = Math.max(from, end - 0.3)
      // Catch up a little at a time rather than by leaps.
      else video.playbackRate = behind > 1.2 ? 1.15 : 1
      if (!playing) {
        await video.play().catch(() => {}) // muted, so allowed; if not, the picture still shows
        playing = true
        onPlaying()
      }
      if (video.currentTime - buffer.buffered.start(0) > KEEP) {
        buffer.remove(0, video.currentTime - KEEP / 2)
        await settled()
      }
    }
  } catch (e) {
    if (signal.aborted) return
    if (mine.signal.aborted) throw new VideoError('The video stopped.')
    throw e
  } finally {
    clearTimeout(quiet)
    signal.removeEventListener('abort', stop)
    mine.abort()
    if (url) {
      URL.revokeObjectURL(url)
      video.removeAttribute('src')
      video.load()
    }
  }
}

// Browsers open six connections to a server at most (without HTTP/2), and
// each video holds one. Some have to be left for everything else.
export const MOST_LIVE = 4
let playing = 0
export function claimSlot(): (() => void) | null {
  if (playing >= MOST_LIVE) return null
  playing++
  let held = true
  return () => {
    if (held) playing--
    held = false
  }
}
