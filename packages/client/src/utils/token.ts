import { TokenClaims, User } from '../types'
import { TokenError } from '../types/errors'

/**
 * Decode JWT token
 */
export function decodeToken(token: string): TokenClaims {
  try {
    const parts = token.split('.')
    if (parts.length !== 3) {
      throw new TokenError('Invalid token format')
    }

    const payload = parts[1]
    const decoded = base64URLDecode(payload)
    return JSON.parse(decoded)
  } catch (error) {
    throw new TokenError(`Failed to decode token: ${error}`)
  }
}

/**
 * Base64 URL decode with UTF-8 support
 */
function base64URLDecode(str: string): string {
  // Replace URL-safe characters
  let base64 = str.replace(/-/g, '+').replace(/_/g, '/')

  // Pad with '=' to make length multiple of 4
  const pad = base64.length % 4
  if (pad) {
    if (pad === 1) {
      throw new Error('Invalid base64 string')
    }
    base64 += new Array(5 - pad).join('=')
  }

  // Decode base64 to binary string
  const binary = atob(base64)

  // Convert binary string to UTF-8
  // Handle multi-byte UTF-8 characters properly
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i)
  }

  // Decode UTF-8 bytes to string
  return new TextDecoder('utf-8').decode(bytes)
}

/**
 * Extract user from ID token
 */
export function extractUser(idToken: string): User {
  const claims = decodeToken(idToken)

  return {
    ...claims,
    sub: claims.sub,
    email: claims.email || '',
    email_verified: claims.email_verified || false,
    name: claims.name,
    given_name: claims.given_name,
    family_name: claims.family_name,
    picture: claims.picture,
    locale: claims.locale,
    zoneinfo: claims.zoneinfo,
    updated_at: claims.updated_at,
  }
}

/**
 * Check if token is expired
 */
export function isTokenExpired(token: string, leeway: number = 60): boolean {
  try {
    const claims = decodeToken(token)
    const now = Math.floor(Date.now() / 1000)
    return claims.exp < (now + leeway)
  } catch {
    return true
  }
}

/**
 * Get token expiration time
 */
export function getTokenExpiration(token: string): number {
  const claims = decodeToken(token)
  return claims.exp * 1000 // Convert to milliseconds
}

/**
 * Verify token audience
 */
export function verifyAudience(token: string, expectedAudience: string): boolean {
  try {
    const claims = decodeToken(token)
    const aud = Array.isArray(claims.aud) ? claims.aud : [claims.aud]
    return aud.includes(expectedAudience)
  } catch {
    return false
  }
}

/** What an ID token has to agree with to be the answer to a request of this client. */
export interface ExpectedIdToken {
  /** The issuer, as its discovery document writes it. */
  issuer: string
  clientId: string
  /** How far this device's clock and the issuer's may be apart (seconds). */
  leeway: number
  /** The nonce the authorization request carried; a renewal has none to compare. */
  nonce?: string
  /** On a renewal: the ID token held until now, which the new one must continue. */
  previous?: string
}

/**
 * Check that an ID token is what this client asked for (OpenID Connect Core
 * §3.1.3.7, and §12.2 for a renewal): the issuer's, for this client, in
 * answer to this request, not expired, and on a renewal the same person's.
 *
 * The signature is not among the checks: the token came straight from the
 * issuer's token endpoint over TLS, which the specification accepts in its
 * place. It accepts nothing in place of the others.
 *
 * @throws TokenError with the code `invalid_id_token`
 */
export function checkIdToken(token: unknown, expected: ExpectedIdToken): void {
  const refuse = (why: string): never => {
    throw new TokenError(`ID token refused: ${why}`, 'invalid_id_token')
  }

  if (typeof token !== 'string' || !token) return refuse('the answer has none')
  let claims: TokenClaims
  try {
    claims = decodeToken(token)
  } catch {
    return refuse('it cannot be read')
  }

  if (claims.iss !== expected.issuer) refuse('another issuer issued it')
  const audience = Array.isArray(claims.aud) ? claims.aud : [claims.aud]
  if (!audience.includes(expected.clientId) || (claims.azp !== undefined && claims.azp !== expected.clientId)) {
    refuse('it was issued to another client')
  }
  if (typeof claims.sub !== 'string' || !claims.sub) refuse('it names no user')
  if (typeof claims.exp !== 'number' || claims.exp + expected.leeway <= Date.now() / 1000) {
    refuse("it has expired, or this device's clock is wrong")
  }
  if (expected.nonce !== undefined && claims.nonce !== expected.nonce) refuse('it does not answer this request')
  if (expected.previous !== undefined && claims.sub !== decodeToken(expected.previous).sub) {
    refuse('it is another user\'s')
  }
}
