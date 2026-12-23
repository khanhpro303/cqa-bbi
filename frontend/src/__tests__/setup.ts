import { createPinia, setActivePinia } from 'pinia'

// Shared components such as ChannelLabel read the channel store. A spec that
// cares about store state still installs its own pinia over this one.
setActivePinia(createPinia())
