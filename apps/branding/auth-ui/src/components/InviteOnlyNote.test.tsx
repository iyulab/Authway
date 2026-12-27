import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import '../i18n'
import { InviteOnlyNote } from './InviteOnlyNote'

describe('InviteOnlyNote', () => {
  it.each([
    ['help@example.com', 'mailto:help@example.com'],
    ['https://example.com/contact', 'https://example.com/contact'],
  ])('links to %s, which is an address alone', (contact, href) => {
    render(<InviteOnlyNote contact={contact} />)
    expect(screen.getByRole('link', { name: contact })).toHaveAttribute('href', href)
  })

  it.each(['도입 문의: 02-0000-0000', 'javascript:alert(1)', 'http://example.com', 'https://example.com@elsewhere.example', 'a@example.com?subject=x'])(
    'shows %s as text',
    (contact) => {
      render(<InviteOnlyNote contact={contact} />)
      expect(screen.getByTestId('invite-only-note')).toHaveTextContent(contact)
      expect(screen.queryByRole('link')).toBeNull()
    },
  )

  it('names nobody where the tenant does not', () => {
    render(<InviteOnlyNote />)
    expect(screen.getByTestId('invite-only-note').querySelectorAll('p')).toHaveLength(1)
  })
})
