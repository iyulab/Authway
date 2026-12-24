import { problemMessage } from '../utils/problem'
import React, { useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { useForm } from 'react-hook-form'
import { zodResolver } from '@hookform/resolvers/zod'
import { z } from 'zod'
import { useQuery, useMutation } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { getConfig } from '../config'
import { contract, type Schemas } from '../utils/contract'
import { ApprovalAwaited } from './ApprovalAwaitedPage'

/** What every tenant asks of a password; a tenant may ask for more. */
const LEAST_PASSWORD_LENGTH = 8

// Validation schema - will use i18n messages dynamically
const createAcceptSchema = (t: TFunction, passwordLength: number) => z.object({
  password: z.string().min(passwordLength, t('auth:validation.passwordMin', { length: passwordLength })),
  confirmPassword: z.string().min(1, t('auth:validation.confirmPasswordRequired')),
  firstName: z.string().min(1, t('auth:validation.firstNameRequired')),
  lastName: z.string().min(1, t('auth:validation.lastNameRequired')),
}).refine((data) => data.password === data.confirmPassword, {
  message: t('auth:validation.passwordMismatch'),
  path: ['confirmPassword'],
})

type AcceptFormData = z.infer<ReturnType<typeof createAcceptSchema>>

/** The application an invitation is for, when it names one. */
type InvitationApp = Schemas['InvitationApp']

/** The inviter name the API gives an invitation no person sent (the admin key, the console password). */
const SYSTEM_INVITER = 'system'

/**
 * What a person who accepted an invitation is told when Authway has nowhere to
 * send them: the application by name when the invitation names one, else who
 * invited them, so they know whom to ask for the address.
 */
function nowhereToGo(invitation: InvitationDetails | undefined, t: TFunction): string {
  const tenant = invitation?.tenant_name ?? ''
  if (invitation?.client) return t('auth:invitation.success.signInFromNamedApp', { tenant, name: invitation.client.name })
  const inviter = invitation?.inviter_name
  if (inviter && inviter !== SYSTEM_INVITER) return t('auth:invitation.success.signInFromAppInviter', { tenant, inviter })
  return t('auth:invitation.success.signInFromApp', { tenant })
}

/** Why accepting with a provider did not work, as the API names it. */
const PROVIDER_ERRORS = [
  'address_mismatch',
  'linked_to_another',
  'account_not_verified',
  'account_suspended',
  'provider_unavailable',
  'invitation_unavailable',
  'invalid_request',
] as const

function providerError(t: TFunction, reason: string): string {
  const known = (PROVIDER_ERRORS as readonly string[]).includes(reason) ? reason : 'failed'
  return t(`auth:invitation.providerErrors.${known}`)
}

/**
 * The invitation as the screen that accepts it is told of it. What the lookup by the link's token answers is
 * all of the contract's `Invitation`; the receipt a provider sign-in leaves answers the organization and,
 * when they are known, the rest — so only the organization is certain.
 */
type InvitationDetails = Pick<Schemas['Invitation'], 'tenant_name'> &
  Partial<Pick<Schemas['Invitation'], 'email' | 'inviter_name' | 'message' | 'sign_in_with' | 'client' | 'self_requested' | 'needs_approval'>>

/**
 * Where a person who accepted an invitation for an application goes next:
 * the address where the application starts a sign-in, told the issuer and
 * whom to expect (OpenID Connect Core 1.0 section 4) — or, without one, the
 * application's home page. Only an https address is followed.
 */
export function continueTo(app: InvitationApp, issuer: string | undefined, email: string | undefined): string | undefined {
  const https = (raw?: string) => {
    try {
      const u = raw ? new URL(raw) : undefined
      return u && u.protocol === 'https:' ? u : undefined
    } catch {
      return undefined
    }
  }
  const start = https(app.initiate_login_uri)
  if (start && issuer) {
    start.searchParams.set('iss', issuer)
    // Whom to expect, when the screen knows (a receipt may not say).
    if (email) start.searchParams.set('login_hint', email)
    return start.toString()
  }
  return https(app.client_uri)?.toString()
}

/** The invitation, and the length the password it asks for has to have. */
interface ShownInvitation {
  invitation: InvitationDetails
  passwordLength: number
}

const inputClass =
  'mt-1 appearance-none relative block w-full px-3 py-2 border border-gray-300 placeholder-gray-500 text-gray-900 rounded-md focus:outline-hidden focus:ring-indigo-500 focus:border-indigo-500 focus:z-10 sm:text-sm'

const AcceptInvitationPage: React.FC = () => {
  const { t } = useTranslation(['auth', 'common'])
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [error, setError] = useState<string | null>(null)
  const [success, setSuccess] = useState(false)
  // The address is proved, and somebody approves the person before they have an account.
  const [awaited, setAwaited] = useState(false)

  const token = searchParams.get('token') ?? ''
  const flow = searchParams.get('flow')
  // Back from accepting with a provider: either a receipt to show, or why it did not work.
  const receiptId = searchParams.get('receipt') ?? ''
  const returnedError = searchParams.get('error')
  const apiUrl = getConfig().apiUrl

  // Validate the invitation token up front. The subject email is fixed by the
  // invitation and never chosen by the user.
  const {
    data: shown,
    isLoading,
    isError,
  } = useQuery<ShownInvitation>({
    queryKey: ['invitation', token],
    enabled: token !== '',
    retry: false,
    queryFn: async () => {
      const { data, response } = await contract().GET('/api/v1/invitations/token/{token}', { params: { path: { token } } })
      if (!response.ok || !data) {
        throw new Error('invitation not acceptable')
      }
      return {
        invitation: data.invitation,
        passwordLength: Number(data.password_min_length) || LEAST_PASSWORD_LENGTH,
      }
    },
  })
  // What the accept screen shows after an invitation was accepted with a
  // provider: the accepted invitation can no longer be read by its token.
  const { data: receipt, isError: receiptFailed } = useQuery<InvitationDetails>({
    queryKey: ['invitation-receipt', receiptId],
    enabled: receiptId !== '',
    retry: false,
    queryFn: async () => {
      const { data, response } = await contract().GET('/api/v1/invitations/receipts/{id}', { params: { path: { id: receiptId } } })
      if (!response.ok || !data) throw new Error('receipt unavailable')
      return data.invitation
    },
  })
  const invitation = receipt ?? shown?.invitation

  // The issuer, for sending the person on to the application the invitation
  // is for (OpenID Connect Core 1.0 section 4).
  const { data: issuer } = useQuery<string>({
    queryKey: ['bootstrap-issuer'],
    enabled: Boolean(invitation?.client?.initiate_login_uri),
    retry: false,
    queryFn: async () => {
      const { data, response } = await contract().GET('/.well-known/authway-config')
      if (!response.ok || !data) throw new Error('bootstrap document unavailable')
      return data.issuer
    },
  })
  const next = invitation?.client ? continueTo(invitation.client, issuer, invitation.email) : undefined

  const acceptSchema = createAcceptSchema(t, shown?.passwordLength ?? LEAST_PASSWORD_LENGTH)
  const {
    register,
    handleSubmit,
    formState: { errors, isSubmitting },
  } = useForm<AcceptFormData>({ resolver: zodResolver(acceptSchema) })

  const acceptMutation = useMutation({
    mutationFn: async (data: AcceptFormData) => {
      const { error: refusal, response } = await contract().POST('/api/v1/invitations/accept', {
        body: {
          token,
          name: `${data.firstName} ${data.lastName}`.trim(),
          password: data.password,
        },
      })
      if (!response.ok) {
        // The lookup's length can be behind the tenant's by the time the
        // form is sent; the refusal carries the one in force.
        if (refusal?.code === 'password_too_short') {
          throw new Error(t('auth:validation.passwordMin', { length: refusal.min_length ?? LEAST_PASSWORD_LENGTH }))
        }
        if (refusal?.code === 'password_breached') throw new Error(t('auth:validation.passwordBreached'))
        throw new Error(problemMessage(refusal, t('common:errorOccurred')))
      }
      return response.status
    },
    onSuccess: (status) => {
      // Approving each person was turned on after the form was shown.
      if (status === 202) {
        setAwaited(true)
        return
      }
      setSuccess(true)
      setError(null)
      // Only a sign-in an app started has somewhere to go on to. An invitation
      // opened from its email — the usual way — has none: the sign-in screen
      // means nothing without the app's flow, so the person stays here and is
      // told to sign in from the app.
      if (flow) {
        setTimeout(() => {
          navigate(`/login?flow=${encodeURIComponent(flow)}`)
        }, 3000)
      }
    },
    onError: (err: Error) => {
      setError(err.message)
    },
  })

  const askForApproval = useMutation({
    mutationFn: async (name: string) => {
      const { error: refusal, response } = await contract().POST('/api/v1/invitations/accept', { body: { token, name } })
      if (!response.ok) throw new Error(problemMessage(refusal, t('common:errorOccurred')))
      return response.status
    },
    onSuccess: () => setAwaited(true),
    onError: (err: Error) => setError(err.message),
  })

  const onSubmit = (data: AcceptFormData) => {
    setError(null)
    acceptMutation.mutate(data)
  }

  if (awaited) return <ApprovalAwaited />

  const shell = (children: React.ReactNode) => (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8 relative">
      <div className="max-w-md w-full space-y-8">{children}</div>
    </div>
  )

  // Missing/invalid/expired invitation, or no token at all: invitation-only, so
  // there is no public self-registration fallback.
  if ((receiptId === '' && (token === '' || isError)) || receiptFailed) {
    return shell(
      <div className="text-center">
        <h2 className="mt-6 text-3xl font-extrabold text-gray-900">{t('auth:invitation.invalidTitle')}</h2>
        <p className="mt-2 text-sm text-gray-600">{t('auth:invitation.invalidMessage')}</p>
        {returnedError && <p className="mt-2 text-sm text-red-700">{providerError(t, returnedError)}</p>}
        {flow && (
          <button
            type="button"
            onClick={() => navigate(`/login?flow=${encodeURIComponent(flow)}`)}
            className="mt-6 text-sm text-indigo-600 hover:text-indigo-500"
          >
            {t('auth:invitation.backToLogin')}
          </button>
        )}
      </div>
    )
  }

  if ((isLoading && receiptId === '') || !invitation) {
    return shell(
      <div className="text-center">
        <div className="mx-auto animate-spin rounded-full h-8 w-8 border-b-2 border-indigo-600"></div>
        <p className="mt-4 text-sm text-gray-600">{t('auth:invitation.loading')}</p>
      </div>
    )
  }

  if (success || receipt) {
    return shell(
      <div className="text-center">
        <div className="mx-auto h-12 w-12 flex items-center justify-center rounded-full bg-green-100">
          <svg className="h-6 w-6 text-green-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M5 13l4 4L19 7" />
          </svg>
        </div>
        <h2 className="mt-6 text-3xl font-extrabold text-gray-900">{t('auth:invitation.success.title')}</h2>
        <p className="mt-2 text-sm text-gray-600">{t('auth:invitation.success.message')}</p>
        {invitation?.message?.trim() ? (
          // The sender's own words, as plain text: it is free text from a person, so it is never made a link.
          <figure className="mt-4 rounded-md bg-gray-50 px-4 py-3 text-left">
            <figcaption className="text-xs font-medium text-gray-500">{t('auth:invitation.success.senderMessage')}</figcaption>
            <blockquote className="mt-1 whitespace-pre-wrap break-words text-sm text-gray-700">{invitation.message}</blockquote>
          </figure>
        ) : null}
        {!flow && next && invitation?.client ? (
          <a
            href={next}
            className="mt-6 inline-flex justify-center py-2 px-4 rounded-md text-sm font-medium text-white bg-indigo-600 hover:bg-indigo-700"
          >
            {t('auth:invitation.success.continueTo', { name: invitation.client.name })}
          </a>
        ) : (
          <p className="mt-1 text-sm text-gray-500">
            {flow ? t('auth:invitation.success.redirect') : nowhereToGo(invitation, t)}
          </p>
        )}
      </div>
    )
  }

  if (invitation.needs_approval) {
    return shell(
      <form
        className="space-y-6"
        onSubmit={(e) => {
          e.preventDefault()
          setError(null)
          askForApproval.mutate(String(new FormData(e.currentTarget).get('name') ?? '').trim())
        }}
      >
        <div className="text-center">
          <h2 className="text-3xl font-extrabold text-gray-900">{t('auth:signUp.confirmTitle')}</h2>
          <p className="mt-2 text-sm text-gray-600">{t('auth:signUp.confirmSubtitle', { tenant: invitation.tenant_name })}</p>
          <p className="mt-2 font-medium text-gray-900">{invitation.email}</p>
        </div>
        {error && <div role="alert" className="rounded-md bg-red-50 p-4 text-sm text-red-700">{error}</div>}
        <div>
          <label htmlFor="name" className="block text-sm font-medium text-gray-700">{t('auth:signUp.nameLabel')}</label>
          <input id="name" name="name" type="text" autoComplete="name" maxLength={200} required className={inputClass} />
        </div>
        <button
          type="submit"
          disabled={askForApproval.isPending}
          className="w-full flex justify-center py-2 px-4 rounded-md text-sm font-medium text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 disabled:opacity-50"
        >
          {t('auth:signUp.confirmSubmit')}
        </button>
      </form>
    )
  }

  return shell(
    <>
      <div>
        <div className="mx-auto h-12 w-12 flex items-center justify-center rounded-full bg-indigo-100">
          <svg className="h-6 w-6 text-indigo-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M18 9v3m0 0v3m0-3h3m-3 0h-3m-2-5a4 4 0 11-8 0 4 4 0 018 0zM3 20a6 6 0 0112 0v1H3v-1z" />
          </svg>
        </div>
        <h2 className="mt-6 text-center text-3xl font-extrabold text-gray-900">{t(invitation.self_requested ? 'auth:signUp.finishTitle' : 'auth:invitation.title')}</h2>
        <p className="mt-2 text-center text-sm text-gray-600">
          {t(invitation.self_requested ? 'auth:signUp.finishSubtitle' : 'auth:invitation.subtitle', { tenant: invitation.tenant_name })}
        </p>
      </div>

      {invitation.sign_in_with?.includes('google') && (
        <div className="mt-8">
          <button
            type="button"
            onClick={() => window.location.assign(`${apiUrl}/api/v1/invitations/token/${encodeURIComponent(token)}/social/google`)}
            className="w-full flex justify-center items-center py-2 px-4 border border-gray-300 rounded-md text-sm font-medium text-gray-700 bg-white hover:bg-gray-50"
          >
            {t('auth:invitation.continueWithGoogle')}
          </button>
          <p className="mt-2 text-center text-xs text-gray-500">{t('auth:invitation.continueWithGoogleHint', { email: invitation.email })}</p>
          <div className="mt-4 relative">
            <div className="absolute inset-0 flex items-center"><div className="w-full border-t border-gray-300" /></div>
            <div className="relative flex justify-center text-sm"><span className="px-2 bg-gray-50 text-gray-500">{t('auth:invitation.orSetPassword')}</span></div>
          </div>
        </div>
      )}

      <form className="mt-8 space-y-6" onSubmit={handleSubmit(onSubmit)}>
        {returnedError && (
          <div className="rounded-md bg-red-50 p-4">
            <div className="text-sm text-red-700">{providerError(t, returnedError)}</div>
          </div>
        )}
        {error && (
          <div className="rounded-md bg-red-50 p-4">
            <div className="text-sm text-red-700">{error}</div>
          </div>
        )}

        <div className="space-y-4">
          <div>
            <label className="block text-sm font-medium text-gray-700">{t('auth:invitation.emailLabel')}</label>
            <input type="email" value={invitation.email} readOnly disabled className={`${inputClass} bg-gray-100`} />
          </div>

          <div className="grid grid-cols-2 gap-4">
            <div>
              <label htmlFor="firstName" className="block text-sm font-medium text-gray-700">
                {t('auth:register.firstNameLabel')}
              </label>
              <input id="firstName" {...register('firstName')} type="text" autoComplete="given-name" className={inputClass} placeholder={t('auth:register.firstNamePlaceholder')} />
              {errors.firstName && <p className="mt-1 text-sm text-red-600">{errors.firstName.message}</p>}
            </div>
            <div>
              <label htmlFor="lastName" className="block text-sm font-medium text-gray-700">
                {t('auth:register.lastNameLabel')}
              </label>
              <input id="lastName" {...register('lastName')} type="text" autoComplete="family-name" className={inputClass} placeholder={t('auth:register.lastNamePlaceholder')} />
              {errors.lastName && <p className="mt-1 text-sm text-red-600">{errors.lastName.message}</p>}
            </div>
          </div>

          <div>
            <label htmlFor="password" className="block text-sm font-medium text-gray-700">
              {t('auth:register.passwordLabel')}
            </label>
            <input id="password" {...register('password')} type="password" autoComplete="new-password" className={inputClass} placeholder={t('auth:register.passwordPlaceholder')} />
            {errors.password && <p className="mt-1 text-sm text-red-600">{errors.password.message}</p>}
          </div>

          <div>
            <label htmlFor="confirmPassword" className="block text-sm font-medium text-gray-700">
              {t('auth:register.confirmPasswordLabel')}
            </label>
            <input id="confirmPassword" {...register('confirmPassword')} type="password" autoComplete="new-password" className={inputClass} placeholder={t('auth:register.confirmPasswordPlaceholder')} />
            {errors.confirmPassword && <p className="mt-1 text-sm text-red-600">{errors.confirmPassword.message}</p>}
          </div>
        </div>

        <div>
          <button
            type="submit"
            disabled={isSubmitting || acceptMutation.isPending}
            className="group relative w-full flex justify-center py-2 px-4 border border-transparent text-sm font-medium rounded-md text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 disabled:opacity-50 disabled:cursor-not-allowed"
          >
            {isSubmitting || acceptMutation.isPending ? (
              <div className="flex items-center">
                <div className="animate-spin rounded-full h-4 w-4 border-b-2 border-white mr-2"></div>
                {t('auth:invitation.submitting')}
              </div>
            ) : (
              t(invitation.self_requested ? 'auth:signUp.finishSubmit' : 'auth:invitation.submitButton')
            )}
          </button>
        </div>
      </form>
    </>
  )
}

export default AcceptInvitationPage
