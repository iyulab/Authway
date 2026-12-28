import React, { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { Button, Input, Modal, Textarea } from '@/components/ui'
import { apiErrorMessage, applicationsApi, serverRefusal, type Application } from '@/lib/api'

export interface ApplicationFormModalProps {
  /** The application to change; without one the form adds one. */
  application?: Application
  onClose: () => void
  onSaved: (application: Application) => void
}

/** Names an application and its own servers. A refusal is said at the field it is about. */
export const ApplicationFormModal: React.FC<ApplicationFormModalProps> = ({ application, onClose, onSaved }) => {
  const { t } = useTranslation('applications')
  const queryClient = useQueryClient()
  const [name, setName] = useState(application?.name ?? '')
  const [description, setDescription] = useState(application?.description ?? '')
  const [servers, setServers] = useState((application?.audience ?? []).join('\n'))

  const save = useMutation({
    mutationFn: async () => {
      const audience = [...new Set(servers.split('\n').map((s) => s.trim()).filter(Boolean))]
      const body = { name: name.trim(), description: description.trim(), audience }
      return (await (application ? applicationsApi.update(application.id, body) : applicationsApi.create(body))).data
    },
    onSuccess: (saved) => {
      queryClient.invalidateQueries({ queryKey: ['applications'] })
      toast.success(application ? t('saved') : t('made'))
      onSaved(saved)
    },
  })
  const refused = save.error ? apiErrorMessage(save.error, 'applications:form.failed') : undefined
  const aboutServers = !!save.error && String(serverRefusal(save.error)?.field ?? '').startsWith('audience')

  return (
    <Modal isOpen onClose={onClose} title={application ? t('page.edit') : t('create')}>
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
          error={aboutServers ? undefined : refused}
        />
        <Textarea
          label={t('form.description')}
          value={description}
          maxLength={500}
          rows={2}
          onChange={(e) => setDescription(e.target.value)}
        />
        <Textarea
          label={t('form.servers')}
          value={servers}
          rows={2}
          helperText={t('form.serversHelp')}
          onChange={(e) => {
            setServers(e.target.value)
            save.reset()
          }}
          error={aboutServers ? refused : undefined}
        />
        <div className="flex justify-end gap-3">
          <Button type="button" variant="secondary" onClick={onClose} disabled={save.isPending}>
            {t('form.cancel')}
          </Button>
          <Button type="submit" isLoading={save.isPending} disabled={!name.trim()}>
            {application ? t('form.save') : t('form.create')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
