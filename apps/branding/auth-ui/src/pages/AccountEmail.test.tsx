import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { render } from '../test/utils'
import i18n from '../i18n'
import AccountEmail from './AccountEmail'

const json = (status: number, body: unknown) =>
  new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const pending = { email: 'new@example.com', expires_at: '2030-01-01T00:00:00Z' }

// The account screen's address: a code sent to the new one moves the account.
describe('AccountEmail', () => {
  const user = userEvent.setup()
  const signInAgain = vi.fn()
  const onAddress = vi.fn()

  beforeEach(() => {
    i18n.changeLanguage('en')
    vi.clearAllMocks()
  })

  /** Answers each call by "METHOD path"; reading answers a person who may change, unless said. */
  const show = (answers: Record<string, () => Response>, state: object = {}) => {
    const call = vi.fn(async (path: string, init?: RequestInit) => {
      const key = `${init?.method ?? 'GET'} ${path.replace('/api/v1/users/email-change', '') || '/'}`
      if (key === 'GET /') return json(200, { email: 'old@example.com', allowed: true, pending: null, ...state })
      return answers[key]()
    })
    render(<AccountEmail call={call} onAddress={onAddress} signInAgain={signInAgain} />)
    return call
  }
  const ask = async (address = 'new@example.com') => {
    await user.click(await screen.findByRole('button', { name: 'Change address' }))
    await user.type(screen.getByLabelText('New address'), address)
    await user.click(screen.getByRole('button', { name: 'Send the code' }))
  }

  it('moves the account with the code sent to the new address', async () => {
    const call = show({
      'POST /': () => json(200, pending),
      'POST /confirm': () => json(200, { email: 'new@example.com', sessions_ended: 'others' }),
    })
    await ask()
    expect(await screen.findByText(/We sent an email to new@example.com/)).toBeInTheDocument()
    await user.type(screen.getByLabelText('Code from the email'), 'bcdf-ghjk')
    await user.click(screen.getByRole('button', { name: 'Change address' }))

    expect(await screen.findByRole('status')).toHaveTextContent('Your address is now new@example.com. You were signed out everywhere else.')
    expect(onAddress.mock.calls).toEqual([['old@example.com'], ['new@example.com']])
    expect(call.mock.calls.slice(1).map(([, init]) => JSON.parse(String(init?.body)))).toEqual([{ email: 'new@example.com' }, { code: 'BCDF-GHJK' }])
  })

  it('asks to sign in with the new address when this session ended too', async () => {
    show({ 'POST /confirm': () => json(200, { email: 'new@example.com', sessions_ended: 'all' }) }, { pending })
    await user.type(await screen.findByLabelText('Code from the email'), 'BCDF-GHJK')
    await user.click(screen.getByRole('button', { name: 'Change address' }))
    expect(await screen.findByRole('status')).toHaveTextContent('Sign in again with the new address')
    await user.click(screen.getByRole('button', { name: 'Sign in again' }))
    expect(signInAgain).toHaveBeenCalledWith(false)
  })

  it('goes on with a change that waits, and withdraws it', async () => {
    show({ 'DELETE /': () => json(204, null) }, { pending })
    await user.click(await screen.findByRole('button', { name: 'Do not change it' }))
    expect(await screen.findByText("Your account's address is old@example.com.")).toBeInTheDocument()
  })

  it('keeps the form after a wrong code, and starts over when nothing waits any more', async () => {
    let code = 'invalid_code'
    show({ 'POST /confirm': () => json(code === 'invalid_code' ? 400 : 409, { code }) }, { pending })
    await user.type(await screen.findByLabelText('Code from the email'), 'BCDF-GHJK')
    await user.click(screen.getByRole('button', { name: 'Change address' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('The code is not right')
    code = 'no_email_change'
    await user.click(screen.getByRole('button', { name: 'Change address' }))
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('The code no longer works'))
    expect(screen.queryByLabelText('Code from the email')).toBeNull()
  })

  it.each([
    [{ code: 'invalid_request', field: 'email' }, 'This is not an email address.'],
    [{ code: 'address_not_allowed', field: 'email' }, 'Your organization does not allow accounts with this address.'],
    [{ code: 'address_unproved' }, 'sign in once with a link'],
    [{ code: 'address_held', field: 'email' }, 'use the link in the email that address got'],
  ])('says why an address is refused: %o', async (refusal, words) => {
    show({ 'POST /': () => json(400, refusal) })
    await ask('other')
    expect(await screen.findByRole('alert')).toHaveTextContent(words)
    expect(screen.getByLabelText('New address')).toHaveValue('other')
  })

  it('sends the person through sign-in when the last one is too long ago', async () => {
    show({ 'POST /': () => json(401, { code: 'insufficient_user_authentication' }) })
    await ask()
    await user.click(await screen.findByRole('button', { name: 'Sign in again' }))
    expect(signInAgain).toHaveBeenCalledWith(true)
  })

  it('shows nothing where people may not change it', async () => {
    show({}, { allowed: false })
    await waitFor(() => expect(onAddress).toHaveBeenCalledWith('old@example.com'))
    expect(screen.queryByText('Email address')).toBeNull()
  })
})
