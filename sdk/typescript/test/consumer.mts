import { BeaconClient, type HttpOptions } from '@luminyra/beacon'

declare const options: HttpOptions
new BeaconClient(options).redirectUrl('invite')
// @ts-expect-error Outside the typed user API.
new BeaconClient(options).bind({})

import { BeaconAttribution } from '@luminyra/beacon'
const tracker = new BeaconAttribution(new BeaconClient(options), { cache: { storage: sessionStorage, key: 'app' } })
tracker.capture(location.href)
tracker.track('open')
