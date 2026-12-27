import { describe, it, expect } from 'vitest'
import { screen } from '@testing-library/react'
import { render } from '../test/utils'
import SignedOutPage from './SignedOutPage'

describe('SignedOutPage', () => {
  it('says that the person is signed out', () => {
    render(<SignedOutPage />)
    expect(screen.getByRole('heading', { name: '로그아웃되었습니다' })).toBeInTheDocument()
  })
})
