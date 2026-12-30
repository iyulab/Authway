import { problemMessage } from '../utils/problem'
import React, { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { FlowEnded } from '../components/FlowEnded'
import { completeLogout, followRedirect } from '../utils/loginFlow'

interface LogoutErrorState {
  message: string
  fallbackRedirect: string | null
}

/** Origin of the page that sent the user here, to return them to on failure. */
function referrerOrigin(): string | null {
  try {
    return document.referrer ? new URL(document.referrer).origin : null
  } catch {
    return null
  }
}

/**
 * Completes a logout flow. Where an application signs its user out nothing is
 * asked; a sign-out nobody vouches for is confirmed here first, which the
 * backend decides. The backend ends the session and says where to go; the authorization server has already checked that
 * destination against the client's registered post-logout URIs.
 */
const LogoutPage: React.FC = () => {
  const { t } = useTranslation(['auth', 'common'])
  const [searchParams] = useSearchParams()
  const [error, setError] = useState<LogoutErrorState | null>(null)
  const [asking, setAsking] = useState(false)
  const [kept, setKept] = useState(false)
  const [ended, setEnded] = useState(false)
  const submittedRef = useRef<string | null>(null)

  const flow = searchParams.get('flow')

  // On failure, return the user to where they came from after a moment.
  useEffect(() => {
    if (!error?.fallbackRedirect) return
    const timer = window.setTimeout(() => {
      window.location.href = error.fallbackRedirect!
    }, 1000)
    return () => clearTimeout(timer)
  }, [error])

  const signOut = useCallback((id: string, confirmed: boolean) => {
    completeLogout(id, confirmed)
      .then((data) => {
        if (data.next === 'redirect' && data.redirect_to) {
          followRedirect(data.redirect_to)
        } else if (data.next === 'confirm' && !confirmed) {
          setAsking(true)
        } else if (data.code === 'flow_expired') {
          setEnded(true)
        } else {
          setError({ message: problemMessage(data, t('auth:logout.error')), fallbackRedirect: referrerOrigin() })
        }
      })
      .catch((err) => {
        console.error('[Authway Logout] Network or parsing error', err)
        setError({ message: t('auth:logout.networkError'), fallbackRedirect: referrerOrigin() })
      })
  }, [t])

  useEffect(() => {
    if (!flow) {
      setError({ message: t('auth:logout.missingFlow'), fallbackRedirect: referrerOrigin() })
      return
    }
    // Strict Mode mounts twice; a logout flow can only be completed once.
    if (submittedRef.current === flow) return
    submittedRef.current = flow
    signOut(flow, false)
  }, [flow, signOut, t])

  // Most often someone who signed out and went back. An address that ran out
  // unused answers the same, so it does not say that they are signed out.
  if (ended) return <FlowEnded title={t('auth:logout.endedTitle')} message={t('auth:logout.endedMessage')} />

  if (error) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-gray-50">
        <div className="text-center max-w-md px-4">
          <h1 className="text-2xl font-bold text-gray-900 mb-4">{t('auth:logout.error')}</h1>
          <p className="text-red-600 mb-4 text-sm">{error.message}</p>
          {error.fallbackRedirect ? (
            <p className="text-gray-600">{t('auth:logout.redirecting')}</p>
          ) : (
            <p className="text-gray-600">{t('auth:logout.closeWindow')}</p>
          )}
        </div>
      </div>
    )
  }

  if (kept) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-gray-50">
        <div className="text-center max-w-md px-4" role="status">
          <h1 className="text-2xl font-bold text-gray-900 mb-2">{t('auth:logout.keptTitle')}</h1>
          <p className="text-gray-600">{t('auth:logout.closeWindow')}</p>
        </div>
      </div>
    )
  }

  if (asking && flow) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-gray-50">
        <div className="text-center max-w-md px-4">
          <h1 className="text-2xl font-bold text-gray-900 mb-2">{t('auth:logout.confirmTitle')}</h1>
          <p className="text-gray-600 mb-6">{t('auth:logout.confirmMessage')}</p>
          <button
            type="button"
            onClick={() => {
              setAsking(false)
              signOut(flow, true)
            }}
            className="w-full flex justify-center py-3 px-4 border border-transparent text-sm font-medium rounded-md text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500"
          >
            {t('auth:logout.title')}
          </button>
          <button
            type="button"
            onClick={() => {
              // Nothing has ended and nothing needs telling: the request to
              // sign out runs out by itself. Without a page to go back to, the
              // screen says how things stand.
              setAsking(false)
              setKept(true)
              if (window.history.length > 1) window.history.back()
            }}
            className="w-full flex justify-center mt-3 py-3 px-4 border border-gray-300 text-sm font-medium rounded-md text-gray-700 bg-white hover:bg-gray-50 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500"
          >
            {t('auth:logout.stay')}
          </button>
        </div>
      </div>
    )
  }

  return (
    <div className="min-h-screen flex items-center justify-center bg-gray-50">
      <div className="text-center">
        <div className="inline-block animate-spin rounded-full h-12 w-12 border-b-2 border-indigo-600 mb-4"></div>
        <h1 className="text-2xl font-bold text-gray-900 mb-2">{t('auth:logout.loggingOut')}</h1>
        <p className="text-gray-600">{t('auth:logout.pleaseWait')}</p>
      </div>
    </div>
  )
}

export default LogoutPage
