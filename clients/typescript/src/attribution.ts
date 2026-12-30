import type { BeaconClient } from './beacon.js'

export interface AttributionOptions {
  /** Use a per-app, per-environment and per-profile key. Defaults to memory only. */
  cache?: { storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>, key: string }
  ttlMs?: number
}

const valid = (code: unknown): code is string => typeof code === 'string' && /^[A-Za-z0-9_-]{22}$/.test(code)
const maxAge = 30 * 86_400_000

/** One consent lifecycle per instance. No cache reads or tracking until explicitly enabled. */
export class BeaconAttribution {
  readonly #cache: AttributionOptions['cache']
  readonly #ttl: number
  #consent?: AbortController
  #touch?: { code: string, at: number }

  constructor(private readonly client: BeaconClient, { cache, ttlMs = 86_400_000 }: AttributionOptions = {}) {
    if (!Number.isSafeInteger(ttlMs) || ttlMs < 1 || ttlMs > maxAge) throw new RangeError('Invalid touch TTL')
    if (cache && !cache.key.trim()) throw new TypeError('Expected a scoped cache key')
    this.#cache = cache
    this.#ttl = ttlMs
  }

  setConsent(allowed: boolean) {
    if (allowed === true) {
      this.#consent ??= new AbortController()
      return
    }
    const previous = this.#consent
    this.#consent = undefined
    this.#touch = undefined
    previous?.abort()
    this.#cache?.storage.removeItem(this.#cache.key)
  }

  capture(url: URL | string): boolean {
    if (!this.#consent) return false
    const codes = new URL(url).searchParams.getAll('bc')
    const code = codes[0]
    if (codes.length !== 1 || !valid(code)) return false
    const next = { code, at: Date.now() }
    this.#cache?.storage.setItem(this.#cache.key, JSON.stringify(next))
    this.#touch = next
    return true
  }

  #current() {
    if (!this.#consent) return
    if (this.#cache) {
      const value = this.#cache.storage.getItem(this.#cache.key)
      if (value === null) return
      try { this.#touch = JSON.parse(value) } catch { this.#touch = undefined }
    }
    const touch = this.#touch
    if (!this.#cache && !touch) return
    const now = Date.now()
    if (valid(touch?.code) && Number.isSafeInteger(touch.at) && touch.at <= now && now - touch.at < this.#ttl) {
      return { touch: touch.code, signal: this.#consent.signal }
    }
    this.#cache?.storage.removeItem(this.#cache.key)
    this.#touch = undefined
  }

  async track(event: string, platform = 'web', signal?: AbortSignal): Promise<boolean> {
    const current = this.#current()
    if (!current) return false
    if (!/^[a-z][a-z0-9_-]{0,31}$/.test(platform)) throw new TypeError('Invalid platform')
    await this.client.track({ touch: current.touch, event, platform },
      signal ? AbortSignal.any([signal, current.signal]) : current.signal)
    return true
  }

  async bind(signal?: AbortSignal): Promise<boolean> {
    const current = this.#current()
    if (!current) return false
    await this.client.bind(current.touch, signal ? AbortSignal.any([signal, current.signal]) : current.signal)
    return true
  }

  /** Explicit account erasure, independent of permission to collect new events. */
  async forget(signal?: AbortSignal) {
    this.setConsent(false)
    await this.client.forget(signal)
  }
}
