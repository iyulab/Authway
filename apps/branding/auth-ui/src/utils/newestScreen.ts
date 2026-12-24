import { useEffect } from 'react'
import { followRedirect } from './loginFlow'

/**
 * Keeps a sign-in or consent screen usable when the same application opens
 * another one in the same browser.
 *
 * The authorization server lets a browser finish only the request it opened
 * last for an application. Someone with the application in two tabs has two
 * sign-in screens, and the earlier one would take the right password and end
 * in an error at the application. So each screen notes its flow where the
 * browser's other tabs see it, and one that is no longer the newest starts its
 * request over when the user comes back to it. If they signed in meanwhile, it
 * goes straight on to the application.
 *
 * It takes the user's hand on the screen: a screen never answers another's
 * opening by itself, so two of them never keep restarting each other — not even
 * under a browser driven by a program, where every tab says it has the focus.
 */
export interface OpenScreen {
  kind: 'login' | 'consent'
  /** The application the screen is for: its client id, or its name where the id is not given. */
  client: string
  flow: string
  /** The provider's address that starts the request over; without it any screen can be finished. */
  restartTo?: string
}

/** Flows remembered per application: enough to tell a reloaded earlier screen from a new one. */
const KEPT = 10

let open: OpenScreen | undefined

const keyOf = (screen: OpenScreen) => `authway_screens:${screen.kind}:${screen.client}`

/** The flows opened for the screen's application, newest first. */
function flowsOf(screen: OpenScreen): string[] {
  try {
    const kept: unknown = JSON.parse(localStorage.getItem(keyOf(screen)) ?? '[]')
    return Array.isArray(kept) ? kept.filter((f): f is string => typeof f === 'string') : []
  } catch {
    return []
  }
}

/** Starts the open screen's request over if a later one was opened and the user is here. */
function restartIfOvertaken(): void {
  if (!open?.restartTo || !document.hasFocus()) return
  const flows = flowsOf(open)
  if (flows.length === 0 || flows[0] === open.flow) return
  const to = open.restartTo
  open = undefined
  followRedirect(to)
}

/** Notes that screen is shown. One shown again (a reload) keeps its place. */
export function screenOpened(screen: OpenScreen): void {
  open = screen
  if (!screen.restartTo) return
  const flows = flowsOf(screen)
  if (!flows.includes(screen.flow)) {
    try {
      localStorage.setItem(keyOf(screen), JSON.stringify([screen.flow, ...flows].slice(0, KEPT)))
    } catch {
      // Without storage the tabs do not know of each other, as before.
    }
  }
  restartIfOvertaken()
}

/** What a user does to a screen they come back to, or are on already. */
const USES = ['focus', 'focusin', 'pointerdown', 'keydown', 'pageshow'] as const

/** Checks, whenever the user takes up the open screen, whether it was overtaken. */
export function useNewestScreen(): void {
  useEffect(() => {
    for (const use of USES) window.addEventListener(use, restartIfOvertaken)
    return () => {
      for (const use of USES) window.removeEventListener(use, restartIfOvertaken)
    }
  }, [])
}
