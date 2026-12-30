import { Http, segment, type HttpOptions } from './http.js'

export interface BeaconEvent {
  touch: string
  event: string
  platform?: string
}

export interface ShareLink {
  code: string
  url: string
}

export class BeaconClient {
  readonly #http: Http

  constructor(options: HttpOptions) {
    this.#http = new Http(options)
  }

  /** Navigate to this URL. Beacon's redirect supplies the touch in the bc query parameter. */
  redirectUrl(code: string): string {
    return this.#http.endpoint('/r/' + segment(code)).href
  }

  track(event: BeaconEvent, signal?: AbortSignal): Promise<void> {
    return this.#http.request('POST', '/beacon/v1/events', event, { signal, auth: 'public' })
  }

  share(code: string, signal?: AbortSignal): Promise<ShareLink> {
    return this.#http.request('POST', '/beacon/v1/share', { code }, { signal })
  }

  bind(touch: string, signal?: AbortSignal): Promise<void> {
    return this.#http.request('POST', '/beacon/v1/bind', { touch }, { signal })
  }

  forget(signal?: AbortSignal): Promise<void> {
    return this.#http.request('POST', '/beacon/v1/forget', {}, { signal })
  }
}
