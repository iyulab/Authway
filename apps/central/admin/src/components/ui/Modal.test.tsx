import { describe, it, expect } from 'vitest'
import { render, screen } from '@/test/utils'
import { Modal } from './Modal'
import { ConfirmDialog } from './ConfirmDialog'

describe('dialogs', () => {
  it('names a dialog by its title and description', () => {
    render(
      <Modal isOpen onClose={() => {}} title="Edit Webhook" description="Where events are sent">
        body
      </Modal>,
    )
    const dialog = screen.getByRole('dialog', { name: 'Edit Webhook' })
    expect(dialog).toHaveAttribute('aria-modal', 'true')
    expect(dialog).toHaveAccessibleDescription('Where events are sent')
  })

  it('names a confirmation by the title and message it draws', () => {
    render(<ConfirmDialog isOpen onClose={() => {}} onConfirm={() => {}} title="Delete Client" message="This cannot be undone." />)
    expect(screen.getByRole('dialog', { name: 'Delete Client' })).toHaveAccessibleDescription('This cannot be undone.')
  })
})
