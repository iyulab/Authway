import React from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui'
import { HeldRolesList } from '@/components/applications/HeldRolesList'
import { UserForm, UserFormData } from './UserForm'
import { User } from '@/lib/api'

export interface UserFormModalProps {
  isOpen: boolean
  onClose: () => void
  onSubmit: (data: UserFormData) => void
  user: User
  /** Opens what changes the account's address. */
  onChangeAddress?: () => void
  isSubmitting?: boolean
}

export const UserFormModal: React.FC<UserFormModalProps> = ({
  isOpen,
  onClose,
  onSubmit,
  user,
  onChangeAddress,
  isSubmitting = false,
}) => {
  const { t } = useTranslation('users')
  return (
    <Modal isOpen={isOpen} onClose={onClose} title={t('form.modalTitle')} size="md">
      <div className="mb-4 empty:hidden">
        <HeldRolesList of="user" id={user.id} heading={<h3 className="text-sm font-medium text-gray-500">{t('form.roles')}</h3>} />
      </div>
      <UserForm
        initialData={user}
        onSubmit={onSubmit}
        onCancel={onClose}
        onChangeAddress={onChangeAddress}
        isSubmitting={isSubmitting}
        submitLabel={t('form.update')}
      />
    </Modal>
  )
}

export default UserFormModal
