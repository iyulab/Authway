import React, { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { Button, Input, Modal, Textarea } from '@/components/ui'
import { apiErrorMessage, groupsApi, type Group } from '@/lib/api'

export interface GroupFormModalProps {
  /** The group to change; without one the form creates one. */
  group?: Group
  onClose: () => void
  onSaved: (group: Group) => void
}

/** Names a group and says what it is for. What the API refuses is said at the name: it is what a refusal is about. */
export const GroupFormModal: React.FC<GroupFormModalProps> = ({ group, onClose, onSaved }) => {
  const { t } = useTranslation('groups')
  const queryClient = useQueryClient()
  const [name, setName] = useState(group?.name ?? '')
  const [description, setDescription] = useState(group?.description ?? '')

  const save = useMutation({
    mutationFn: async () => {
      const body = { name: name.trim(), description: description.trim() }
      return (await (group ? groupsApi.update(group.id, body) : groupsApi.create(body))).data
    },
    onSuccess: (saved) => {
      queryClient.invalidateQueries({ queryKey: ['groups'] })
      toast.success(group ? t('saved') : t('made'))
      onSaved(saved)
    },
  })

  return (
    <Modal isOpen onClose={onClose} title={group ? t('page.edit') : t('create')}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (name.trim()) save.mutate()
        }}
      >
        <Input
          label={t('form.name')}
          value={name}
          maxLength={100}
          required
          autoFocus
          onChange={(e) => {
            setName(e.target.value)
            save.reset()
          }}
          error={save.error ? apiErrorMessage(save.error, 'groups:form.failed') : undefined}
        />
        <Textarea
          label={t('form.description')}
          value={description}
          maxLength={500}
          rows={2}
          onChange={(e) => setDescription(e.target.value)}
        />
        <div className="flex justify-end gap-3">
          <Button type="button" variant="secondary" onClick={onClose} disabled={save.isPending}>
            {t('form.cancel')}
          </Button>
          <Button type="submit" isLoading={save.isPending} disabled={!name.trim()}>
            {group ? t('form.save') : t('form.create')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
