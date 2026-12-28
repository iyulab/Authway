import { describe, it, expect, vi, beforeEach } from 'vitest'
import { AuthenticationError } from '@authway/client'
import { render, screen } from '@/test/utils'
import CallbackPage from './CallbackPage'
import * as consoleSignIn from '@/lib/consoleSignIn'
import { inLanguage } from '@/test/language'

inLanguage('ko')
beforeEach(() => vi.restoreAllMocks())

describe('a sign-in that did not succeed', () => {
  it('tells somebody nobody invited how to get in', async () => {
    vi.spyOn(consoleSignIn, 'completeSignIn').mockRejectedValue(new AuthenticationError('No account for this address', 'access_denied'))
    render(<CallbackPage />)
    expect(await screen.findByText('콘솔에 들어오지 못했습니다')).toBeInTheDocument()
    expect(screen.getByText(/초대받은 이메일 주소로 로그인하세요/)).toBeInTheDocument()
    expect(screen.getByText(/도중에 취소했다면/)).toBeInTheDocument()
    expect(screen.getByText('Authway의 답: No account for this address')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '로그인 화면으로' })).toHaveAttribute('href', '/login')
  })

  it('says what went wrong otherwise', async () => {
    vi.spyOn(consoleSignIn, 'completeSignIn').mockRejectedValue(new Error('state mismatch'))
    render(<CallbackPage />)
    expect(await screen.findByText('로그인을 마치지 못했습니다: state mismatch')).toBeInTheDocument()
  })
})
