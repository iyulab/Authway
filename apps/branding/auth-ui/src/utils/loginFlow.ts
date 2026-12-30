import { getConfig } from '../config'
import { contract } from './contract'

export type SocialProvider = 'google' | 'github' | 'microsoft' | 'apple'

/** A document the user's tenant asks them to accept at sign-in. */
export interface TermsDocument {
  kind: string
  version: string
  url: string
  title?: string
}

/** What a login-flow endpoint tells the screen to do next. */
export interface FlowStep {
  next?: 'form' | 'redirect' | 'mfa' | 'terms' | 'email_sent' | 'passkey_offer' | 'approval_awaited' | 'confirm'
  redirect_to?: string
  /** A sign-in accepted at a login domain may make a passkey for the host with this. */
  passkey_offer?: string
  mfa_challenge?: string
  terms_challenge?: string
  terms?: TermsDocument[]
  /** The flow a second factor or terms step belongs to. */
  flow?: string
  detail?: string
  code?: string
}

/** Where a passkey offer waits for its screen: not in the address, which the browser keeps. */
const OFFER_KEY = 'authway_passkey_offer'

/** A sign-in accepted at a login domain, offered a passkey for the host before it goes on. */
export interface PasskeyOffer {
  flow: string
  offer: string
  redirectTo: string
}

/** The offer kept for flow, if there is one. */
export function keptPasskeyOffer(flow: string | null): PasskeyOffer | undefined {
  if (!flow) return undefined
  try {
    const kept = JSON.parse(sessionStorage.getItem(OFFER_KEY) ?? 'null') as PasskeyOffer | null
    return kept && kept.flow === flow && kept.offer && kept.redirectTo ? kept : undefined
  } catch {
    return undefined
  }
}

/** Ends an offer, taken up or not. */
export function dropPasskeyOffer(): void {
  sessionStorage.removeItem(OFFER_KEY)
}

/**
 * The screen a step that is not finished goes on to — the second factor, the
 * documents the user's tenant asks them to accept, the offer of a passkey for
 * the login domain the sign-in was accepted at, or that they have to wait for
 * an approval — or undefined when the
 * step is something else. `flow` is used when the step does not name its own.
 */
export function nextScreen(step: FlowStep, flow?: string | null): string | undefined {
  const owner = step.flow ?? flow
  if (!owner) return undefined
  if (step.next === 'passkey_offer' && step.passkey_offer && step.redirect_to) {
    const offer: PasskeyOffer = { flow: owner, offer: step.passkey_offer, redirectTo: step.redirect_to }
    sessionStorage.setItem(OFFER_KEY, JSON.stringify(offer))
    return `/passkey-offer?${new URLSearchParams({ flow: owner })}`
  }
  if (step.next === 'mfa' && step.mfa_challenge) {
    return `/mfa/verify?${new URLSearchParams({ flow: owner, mfa_challenge: step.mfa_challenge })}`
  }
  if (step.next === 'terms' && step.terms_challenge) {
    return `/terms?${new URLSearchParams({ flow: owner, terms_challenge: step.terms_challenge })}`
  }
  if (step.next === 'approval_awaited') return `/approval-awaited?${new URLSearchParams({ flow: owner })}`
  return undefined
}

/**
 * What a flow endpoint answers, whether it went well or not: the next step, or
 * the problem that stopped it. Both are read the same way by the screens.
 */
export type FlowAnswer = FlowStep & Record<string, any>

/** Reads either answer of a call to the contract's client; an empty body is an empty answer. */
async function answer(call: Promise<{ data?: unknown; error?: unknown }>): Promise<FlowAnswer> {
  const { data, error } = await call
  return (data ?? error ?? {}) as FlowAnswer
}

/** The flow id is opaque to the screens; they only pass it back. */
const flowParams = (flow: string) => ({ params: { path: { flow } } })

/** What a login flow shows: the form, or a way on without one. */
export function getLoginFlow(flow: string): Promise<FlowAnswer> {
  return answer(contract().GET('/api/v1/login-flows/{flow}', flowParams(flow)))
}

export function submitPassword(flow: string, email: string, password: string, remember: boolean): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/password', { ...flowParams(flow), body: { email, password, remember } }))
}

/**
 * A one-time sign-in code an administrator gave an account that has no other
 * way in yet. It is sent in the body, never in the address.
 */
export function submitSignInTicket(flow: string, ticket: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/ticket', { ...flowParams(flow), body: { ticket } }))
}

/** Signs in as a test account, where the installation offers them: nothing is proved. */
export function chooseTestAccount(flow: string, key: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/test-account', { ...flowParams(flow), body: { key } }))
}

/** The second factor: a code from the authenticator, or a recovery code. */
export function submitSecondFactor(flow: string, mfaChallenge: string, code: string, recovery: boolean): Promise<FlowAnswer> {
  const body = { mfa_challenge: mfaChallenge, code }
  return answer(
    recovery
      ? contract().POST('/api/v1/login-flows/{flow}/mfa/recovery', { ...flowParams(flow), body })
      : contract().POST('/api/v1/login-flows/{flow}/mfa', { ...flowParams(flow), body }),
  )
}

/** Mails the account the flow's provider sign-in led to a link that proves its address. */
export function sendAddressProof(flow: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/address-proof', flowParams(flow)))
}

/** Goes back to the application, which is told that the person waits for an approval. */
export function leaveApprovalAwaited(flow: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/approval-awaited', flowParams(flow)))
}

export function requestMagicLink(flow: string, email: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/magic-link', { ...flowParams(flow), body: { email } }))
}

/** Mails someone without an account a link to make one with a password, where the flow says `signup_link`. */
export function requestSignUp(flow: string, email: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/sign-up', { ...flowParams(flow), body: { email } }))
}

export function submitMagicLinkCode(flow: string, code: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/magic-link/code', { ...flowParams(flow), body: { code } }))
}

/** The documents the tenant asks the user to accept, for the challenge a sign-in answered with. */
export function getTerms(flow: string, termsChallenge: string): Promise<FlowAnswer> {
  return answer(contract().GET('/api/v1/login-flows/{flow}/terms', { ...flowParams(flow), params: { path: { flow }, query: { terms_challenge: termsChallenge } } }))
}

export function acceptTerms(flow: string, termsChallenge: string, accepted: { kind: string; version: string }[]): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/terms', { ...flowParams(flow), body: { terms_challenge: termsChallenge, accepted } }))
}

export function declineTerms(flow: string, termsChallenge: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/terms/decline', { ...flowParams(flow), body: { terms_challenge: termsChallenge } }))
}

/** What a consent flow asks, or a way on without asking. */
export function getConsentFlow(flow: string): Promise<FlowAnswer> {
  return answer(contract().GET('/api/v1/consent-flows/{flow}', flowParams(flow)))
}

export function acceptConsent(flow: string, grantScope: string[], remember: boolean): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/consent-flows/{flow}/accept', { ...flowParams(flow), body: { grant_scope: grantScope, remember } }))
}

export function rejectConsent(flow: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/consent-flows/{flow}/reject', flowParams(flow)))
}

/** Signs out, or answers `confirm` when the user has to be asked first; `confirmed` says they were. */
export function completeLogout(flow: string, confirmed = false): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/logout-flows/{flow}', { ...flowParams(flow), ...(confirmed ? { body: { confirmed } } : {}) }))
}

/** The code a user typed on the device page. */
export function submitDeviceUserCode(flow: string, userCode: string): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/device-flows/{flow}', { ...flowParams(flow), body: { user_code: userCode } }))
}

/** What starting a passkey sign-in answers: the browser's input, or why not. */
export interface PasskeyBegin extends FlowStep {
  ceremony_id?: string
  /** The WebAuthn options JSON (request or creation), passed to the browser as it is. */
  options?: unknown
}

export function beginPasskeySignIn(flow: string): Promise<PasskeyBegin> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/passkey/begin', flowParams(flow))) as Promise<PasskeyBegin>
}

/** Sends the device's answer (PublicKeyCredential.toJSON()) and returns the flow's next step. */
export function finishPasskeySignIn(flow: string, ceremonyId: string, credential: Record<string, unknown>, remember: boolean): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/passkey/finish', { ...flowParams(flow), body: { ceremony_id: ceremonyId, credential, remember } }))
}

/** Starts making a passkey for the login domain a sign-in was accepted at. */
export function beginPasskeyOffer(flow: string, offer: string): Promise<PasskeyBegin> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/passkey-offer/begin', { ...flowParams(flow), body: { passkey_offer: offer } })) as Promise<PasskeyBegin>
}

/** Sends the new passkey (PublicKeyCredential.toJSON()); the answer is the way on. */
export function finishPasskeyOffer(flow: string, offer: string, ceremonyId: string, credential: Record<string, unknown>): Promise<FlowAnswer> {
  return answer(contract().POST('/api/v1/login-flows/{flow}/passkey-offer/finish', { ...flowParams(flow), body: { passkey_offer: offer, ceremony_id: ceremonyId, credential } }))
}

/**
 * Follows a flow's redirect_to. A popup navigates in place as well — the
 * client's callback page in the popup reports back to the opener — except
 * for response_mode=form_post, which cannot run in a popup, so the popup
 * flag is dropped first.
 *
 * The screen gives its place in the browser's history to where it leads: its
 * flow is spent, and "back" from the application is not to end on it.
 */
export function followRedirect(redirectTo: string): void {
  try {
    if (new URL(redirectTo).searchParams.get('response_mode') === 'form_post') {
      sessionStorage.removeItem('authway_popup_mode')
    }
  } catch {
    // not an absolute URL; navigate as given
  }
  window.location.replace(redirectTo)
}

/**
 * Leaves for a social provider. This is a page navigation, not a fetch: the
 * backend binds the sign-in to this browser with a cookie it can only set
 * first-party, then redirects to the provider.
 */
export function startSocialSignIn(flow: string, provider: SocialProvider): void {
  // A popup must keep window.opener across the provider round trip; the flag
  // survives the cross-origin redirects that window.opener checks cannot.
  const isPopupMode = window.opener !== null && window.opener !== window
  if (isPopupMode) {
    sessionStorage.setItem('authway_popup_mode', 'true')
  } else {
    sessionStorage.removeItem('authway_popup_mode')
  }
  window.location.assign(`${getConfig().apiUrl}/api/v1/login-flows/${encodeURIComponent(flow)}/social/${provider}`)
}
