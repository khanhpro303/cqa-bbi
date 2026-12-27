import { shallowReactive } from 'vue'
import type { RouterHistory } from 'vue-router'
import { slugify } from '../utils/slug'
import { translateHistory } from './tenant-paths'

// Like the company's short name (tenant-paths.ts), a job's readable address
// exists only in the address bar and in link targets; pages get the job's ID.
//   app: /<company>/jobs/979e984c-943f-…   <->   browser: /<company>/jobs/cskh-fanpage-979e984c
// The end is the start of the ID, so a link still opens after a rename.

export interface JobAddress { id: string; tenant_id: string; name: string }

const jobIDPattern = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i
const pathByID = shallowReactive(new Map<string, string>())
// '' when two jobs of the company start alike: both keep their ID as address.
const idByShort = new Map<string, string>()

const shortKey = (tenantId: string, short: string) => `${tenantId}/${short.toLowerCase()}`

export const isJobID = (segment: string) => jobIDPattern.test(segment)

export function rememberJobPaths(jobs: unknown) {
  if (!Array.isArray(jobs)) return
  for (const job of jobs as Partial<JobAddress>[]) {
    if (!job?.id || !job.tenant_id || !isJobID(job.id)) continue
    const short = job.id.slice(0, 8).toLowerCase()
    const key = shortKey(job.tenant_id, short)
    const known = idByShort.get(key)
    if (known !== undefined && known !== job.id) {
      if (known) pathByID.set(known, known)
      idByShort.set(key, '')
      pathByID.set(job.id, job.id)
      continue
    }
    idByShort.set(key, job.id)
    const name = slugify(job.name || '')
    pathByID.set(job.id, name ? `${name}-${short}` : job.id)
  }
}

export const hasJobPath = (id: string) => pathByID.has(id)

/** The job behind a readable address, or undefined when it is not known (yet). */
export function jobIDForPath(tenantId: string, segment: string): string | undefined {
  const short = /-([0-9a-f]{8})$/i.exec(segment)?.[1]
  return (short && idByShort.get(shortKey(tenantId, short))) || undefined
}

export function forgetJobPaths() {
  pathByID.clear()
  idByShort.clear()
}

function replaceJob(location: string, name: (tenantId: string, segment: string) => string | undefined): string {
  return location.replace(/^\/([^/?#]+)\/jobs\/([^/?#]+)/, (whole, tenantId, segment) => {
    const replacement = name(tenantId, segment)
    return replacement ? `/${tenantId}/jobs/${replacement}` : whole
  })
}

export function withJobPaths(history: RouterHistory): RouterHistory {
  return translateHistory(history,
    location => replaceJob(location, (_, id) => pathByID.get(id)),
    location => replaceJob(location, (tenantId, segment) => isJobID(segment) ? undefined : jobIDForPath(tenantId, segment)))
}
