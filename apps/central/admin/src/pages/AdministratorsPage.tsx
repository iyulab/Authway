import React, { useState } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { ArrowLeftIcon, PlusIcon } from '@heroicons/react/24/outline'
import ConsoleHeader from '@/components/ConsoleHeader'
import { Badge, Button, ConfirmDialog, Input, Loading, Modal, Select } from '@/components/ui'
import { apiErrorMessage, consoleApi, managesAdministrators, refusalAt, serverRefusal, tenantsApi } from '@/lib/api'
import type { ConsoleAdministrator, Invitation, Tenant } from '@/lib/contract'
import { SUPPORTED_LANGUAGES, currentLanguage } from '@/i18n'
import { formatDay } from '@/lib/utils'

type Role = ConsoleAdministrator['role']

/** From how many administrators on the list can be searched. */
const SEARCHED_FROM = 9

/**
 * Who administers what (dev-docs/console-accounts.md): the platform sees
 * everybody and invites; an owner sees and changes who administers its tenants.
 */
const AdministratorsPage: React.FC = () => {
  const { t } = useTranslation('administrators')
  const queryClient = useQueryClient()
  const [inviting, setInviting] = useState(false)
  const [taking, setTaking] = useState<ConsoleAdministrator | null>(null)
  const [changing, setChanging] = useState<{ of: ConsoleAdministrator; role: Role } | null>(null)
  const [revoking, setRevoking] = useState<Invitation | null>(null)
  const [search, setSearch] = useState('')

  const me = useQuery({ queryKey: ['console-me'], queryFn: () => consoleApi.me().then((res) => res.data) })
  const platform = Boolean(me.data?.operator)
  const allowed = managesAdministrators(me.data)
  const memberships = useQuery({
    queryKey: ['administrators'],
    queryFn: () => consoleApi.memberships().then((res) => res.data.memberships),
    enabled: allowed,
  })
  const invitations = useQuery({
    queryKey: ['console-invitations'],
    queryFn: () => consoleApi.invitations().then((res) => res.data.invitations),
    enabled: platform,
  })
  const tenants = useQuery({
    queryKey: ['tenants'],
    queryFn: () => tenantsApi.list().then((res) => (Array.isArray(res.data) ? res.data : [])),
    enabled: allowed,
  })
  const queries = [me, memberships, invitations, tenants]

  const refresh = () => {
    queryClient.invalidateQueries({ queryKey: ['administrators'] })
    queryClient.invalidateQueries({ queryKey: ['console-invitations'] })
    // A change of one's own role changes what the console offers.
    queryClient.invalidateQueries({ queryKey: ['console-me'] })
  }
  const failed = (key: string) => (error: unknown) => {
    toast.error(apiErrorMessage(error, `administrators:toast.${key}`))
    refresh()
  }
  const change = useMutation({
    mutationFn: ({ of, role }: { of: ConsoleAdministrator; role: Role }) =>
      consoleApi.give({ user_id: of.user_id, tenant_id: of.tenant_id ?? undefined, role }),
    onSuccess: () => {
      toast.success(t('toast.changed'))
      refresh()
    },
    onError: failed('changeFailed'),
    onSettled: () => setChanging(null),
  })
  const take = useMutation({
    mutationFn: (id: string) => consoleApi.remove(id),
    onSuccess: () => {
      toast.success(t('toast.removed'))
      refresh()
    },
    onError: failed('changeFailed'),
    onSettled: () => setTaking(null),
  })
  const resend = useMutation({
    mutationFn: ({ id }: Invitation) => consoleApi.resendInvitation(id, currentLanguage()),
    onSuccess: (_, { email }) => {
      toast.success(t('toast.invited', { email }))
      refresh()
    },
    onError: failed('inviteFailed'),
  })
  const revoke = useMutation({
    mutationFn: (id: string) => consoleApi.revokeInvitation(id),
    onSuccess: () => {
      toast.success(t('toast.revoked'))
      refresh()
    },
    onError: failed('revokeFailed'),
    onSettled: () => setRevoking(null),
  })

  const nameOf = (id: string | null | undefined) => tenants.data?.find((tenant) => tenant.id === id)?.name ?? id ?? ''
  const who = (of: ConsoleAdministrator) => of.account.name || of.account.email
  const all = memberships.data ?? []
  const operators = all.filter((m) => m.role === 'operator')
  const inForce = operators.filter((m) => m.account.active)
  // An admin of one tenant may be the owner of another; only the owner's are theirs to change.
  const owned = new Set(me.data?.memberships.filter((m) => m.role === 'owner').map((m) => m.tenant_id))
  const administrators = all
    .filter((m) => m.tenant_id !== null && (platform || owned.has(m.tenant_id)))
    .sort((a, b) => nameOf(a.tenant_id).localeCompare(nameOf(b.tenant_id)))
  const wanted = search.trim().toLowerCase()
  const shown = administrators.filter((m) =>
    [m.account.name, m.account.email, nameOf(m.tenant_id)].some((text) => text.toLowerCase().includes(wanted)),
  )

  const person = (of: ConsoleAdministrator) => (
    <div className="min-w-0 break-words">
      <span className="font-medium text-gray-900">{who(of)}</span>
      {of.user_id === me.data?.user_id && <Badge variant="info" className="ml-2">{t('you')}</Badge>}
      {!of.account.active && <Badge variant="danger" className="ml-2">{t('suspended')}</Badge>}
      <p className="text-sm text-gray-500">
        {[of.account.name && of.account.email, of.tenant_id && nameOf(of.tenant_id)].filter(Boolean).join(' · ')}
      </p>
    </div>
  )
  const takeAway = (of: ConsoleAdministrator) => (
    <Button
      size="sm"
      variant="secondary"
      aria-label={t('giveUpLabel', { who: who(of), role: t(`role.${of.role}`) })}
      onClick={() => setTaking(of)}
    >
      {t('giveUp')}
    </Button>
  )

  let content: React.ReactNode
  if (serverRefusal(me.error)?.code === 'no_console_access') {
    // Whoever took away their own last role is still signed in.
    content = <p className="text-gray-600">{t('noAccess')}</p>
  } else if (queries.some((q) => q.isError)) {
    content = (
      <div className="bg-white border border-gray-200 rounded-xl py-12 text-center" role="alert">
        <p className="text-red-600">{t('loadFailed')}</p>
        <Button className="mt-4" onClick={() => queries.filter((q) => q.isError).forEach((q) => q.refetch())}>
          {t('retry')}
        </Button>
      </div>
    )
  } else if (queries.some((q) => q.isLoading)) {
    content = <Loading message={t('loading')} />
  } else if (!allowed) {
    content = <p className="text-gray-600">{t('notYours')}</p>
  } else {
    content = (
      <>
        {platform && Boolean(invitations.data?.length) && (
          <Section title={t('open.title')}>
            <ul className="divide-y divide-gray-200">
              {invitations.data!.map((invitation) => (
                <Row key={invitation.id}>
                  <div className="min-w-0 break-words">
                    <span className="font-medium text-gray-900">{invitation.email}</span>
                    <p className="text-sm text-gray-500">
                      {[
                        t(`role.${invitation.console_role!}`),
                        invitation.console_tenant_id && nameOf(invitation.console_tenant_id),
                        t('open.until', { date: formatDay(invitation.expires_at) }),
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </p>
                  </div>
                  <div className="flex gap-2">
                    <Button
                      size="sm"
                      variant="secondary"
                      aria-label={t('open.resendLabel', { email: invitation.email })}
                      isLoading={resend.isPending && resend.variables.id === invitation.id}
                      onClick={() => resend.mutate(invitation)}
                    >
                      {t('open.resend')}
                    </Button>
                    <Button
                      size="sm"
                      variant="secondary"
                      aria-label={t('open.revokeLabel', { email: invitation.email })}
                      onClick={() => setRevoking(invitation)}
                    >
                      {t('open.revoke')}
                    </Button>
                  </div>
                </Row>
              ))}
            </ul>
          </Section>
        )}

        {platform && (
          <Section title={t('operators.title')} help={t('operators.help')}>
            {operators.length === 0 ? (
              <p className="px-5 py-8 text-center text-gray-500">{t('operators.none')}</p>
            ) : (
              <ul className="divide-y divide-gray-200">
                {operators.map((m) => (
                  <Row key={m.id}>
                    {person(m)}
                    {inForce.length === 1 && inForce[0].id === m.id && me.data?.actor_type === 'console_user' ? (
                      <p className="text-sm text-gray-500">{t('operators.last')}</p>
                    ) : (
                      takeAway(m)
                    )}
                  </Row>
                ))}
              </ul>
            )}
          </Section>
        )}

        <Section
          title={t('administrators.title')}
          help={t('administrators.help')}
          aside={
            // A search stays in sight while it hides somebody.
            (administrators.length >= SEARCHED_FROM || search) && (
              <div className="w-64">
                <Input
                  type="search"
                  aria-label={t('administrators.find')}
                  placeholder={t('administrators.find')}
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
              </div>
            )
          }
        >
          {shown.length === 0 ? (
            <p className="px-5 py-8 text-center text-gray-500">
              {t(administrators.length ? 'administrators.noMatch' : 'administrators.none')}
            </p>
          ) : (
            <ul className="divide-y divide-gray-200">
              {shown.map((m) => (
                <Row key={m.id}>
                  {person(m)}
                  <div className="flex items-center gap-2">
                    <select
                      aria-label={t('role.of', { who: who(m), tenant: nameOf(m.tenant_id) })}
                      className="rounded-md border border-gray-300 bg-white px-2 py-1.5 text-sm"
                      value={m.role}
                      disabled={change.isPending}
                      onChange={(e) => setChanging({ of: m, role: e.target.value as Role })}
                    >
                      <option value="owner">{t('role.owner')}</option>
                      <option value="admin">{t('role.admin')}</option>
                    </select>
                    {takeAway(m)}
                  </div>
                </Row>
              ))}
            </ul>
          )}
        </Section>
      </>
    )
  }

  return (
    <div className="min-h-screen bg-gray-50">
      <ConsoleHeader />
      <main className="max-w-4xl mx-auto px-4 sm:px-6 lg:px-8 py-8 space-y-6">
        <Link to="/" className="inline-flex items-center gap-1 text-sm text-indigo-600 hover:text-indigo-500">
          <ArrowLeftIcon className="h-4 w-4" />
          {t('back')}
        </Link>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h1 className="text-2xl font-bold text-gray-900">{t('title')}</h1>
            <p className="mt-1 text-sm text-gray-600">{t('subtitle')}</p>
          </div>
          {platform && (
            <Button onClick={() => setInviting(true)}>
              <PlusIcon className="h-5 w-5 mr-2" />
              {t('invite')}
            </Button>
          )}
        </div>
        {content}
      </main>

      {inviting && <InviteModal tenants={tenants.data ?? []} onClose={() => setInviting(false)} onDone={refresh} />}
      <ConfirmDialog
        isOpen={changing !== null}
        onClose={() => setChanging(null)}
        onConfirm={() => changing && change.mutate(changing)}
        title={changing ? t('confirm.changeTitle', { who: who(changing.of), role: t(`role.${changing.role}`) }) : ''}
        message={t(changing?.of.user_id === me.data?.user_id ? 'confirm.changeSelf' : `confirm.to.${changing?.role === 'owner' ? 'owner' : 'admin'}`)}
        confirmText={t('confirm.change')}
        variant={changing?.role === 'owner' ? 'info' : 'warning'}
        isLoading={change.isPending}
      />
      <ConfirmDialog
        isOpen={taking !== null}
        onClose={() => setTaking(null)}
        onConfirm={() => taking && take.mutate(taking.id)}
        title={taking ? t('confirm.title', { who: who(taking), role: t(`role.${taking.role}`) }) : ''}
        message={t(taking?.user_id === me.data?.user_id ? 'confirm.self' : 'confirm.body')}
        confirmText={t('giveUp')}
        variant="danger"
        isLoading={take.isPending}
      />
      <ConfirmDialog
        isOpen={revoking !== null}
        onClose={() => setRevoking(null)}
        onConfirm={() => revoking && revoke.mutate(revoking.id)}
        title={t('confirm.revokeTitle')}
        message={t('confirm.revokeBody', { email: revoking?.email ?? '' })}
        confirmText={t('confirm.revoke')}
        variant="danger"
        isLoading={revoke.isPending}
      />
    </div>
  )
}

const Section: React.FC<{ title: string; help?: string; aside?: React.ReactNode; children: React.ReactNode }> = ({
  title,
  help,
  aside,
  children,
}) => (
  <section aria-label={title} className="bg-white border border-gray-200 rounded-xl">
    <div className="px-5 py-4 border-b border-gray-200 flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 className="font-semibold text-gray-900">{title}</h2>
        {help && <p className="mt-0.5 text-sm text-gray-500">{help}</p>}
      </div>
      {aside}
    </div>
    {children}
  </section>
)

const Row: React.FC<{ children: React.ReactNode }> = ({ children }) => (
  <li className="px-5 py-3 flex flex-wrap items-center justify-between gap-3">{children}</li>
)

const InviteModal: React.FC<{ tenants: Tenant[]; onClose: () => void; onDone: () => void }> = ({ tenants, onClose, onDone }) => {
  const { t } = useTranslation('administrators')
  const [form, setForm] = useState({ email: '', role: 'admin' as Role, tenant: '', locale: currentLanguage() as string, message: '' })
  const invite = useMutation({
    mutationFn: () =>
      consoleApi.invite({
        email: form.email.trim(),
        role: form.role,
        tenant_id: form.role === 'operator' ? undefined : form.tenant,
        message: form.message,
        locale: form.locale,
      }),
    onSuccess: (res) => {
      // An address with an account has the role now; no mail went out.
      const given = 'membership' in res.data
      toast.success(t(given ? 'toast.given' : 'toast.invited', { email: form.email.trim() }))
      onDone()
      onClose()
    },
    onError: (error: unknown) => {
      if (!['email', 'role', 'tenant_id'].some((field) => refusalAt(error, field))) {
        toast.error(apiErrorMessage(error, 'administrators:toast.inviteFailed'))
      }
    },
  })
  const edit = (patch: Partial<typeof form>) => {
    if (invite.error) invite.reset()
    setForm((was) => ({ ...was, ...patch }))
  }

  return (
    <Modal isOpen onClose={onClose} title={t('form.title')}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          invite.mutate()
        }}
      >
        <Input
          label={t('form.email')}
          type="email"
          required
          value={form.email}
          onChange={(e) => edit({ email: e.target.value })}
          error={refusalAt(invite.error, 'email')}
        />
        <Select
          label={t('form.role')}
          value={form.role}
          onChange={(e) => edit({ role: e.target.value as Role })}
          error={refusalAt(invite.error, 'role')}
          options={(['admin', 'owner', 'operator'] as const).map((role) => ({ value: role, label: t(`form.${role}`) }))}
        />
        {form.role !== 'operator' && (
          <Select
            label={t('form.tenant')}
            required
            value={form.tenant}
            onChange={(e) => edit({ tenant: e.target.value })}
            error={refusalAt(invite.error, 'tenant_id')}
            options={[
              { value: '', label: t('form.pickTenant') },
              // Only operators administer the tenant of the console's accounts.
              ...tenants.filter((tenant) => !tenant.is_system).map((tenant) => ({ value: tenant.id, label: tenant.name })),
            ]}
          />
        )}
        <Select
          label={t('form.language')}
          value={form.locale}
          onChange={(e) => edit({ locale: e.target.value })}
          options={SUPPORTED_LANGUAGES.map((l) => ({ value: l.code, label: l.name }))}
        />
        <div>
          <label htmlFor="administrator-message" className="block text-sm font-medium text-gray-700">
            {t('form.message')}
          </label>
          <textarea
            id="administrator-message"
            rows={3}
            maxLength={1000}
            value={form.message}
            onChange={(e) => edit({ message: e.target.value })}
            className="mt-1 block w-full rounded-md border border-gray-300 px-3 py-2 shadow-xs focus:border-indigo-500 focus:ring-indigo-500 sm:text-sm"
          />
        </div>
        <p className="text-xs text-gray-500">{t('form.note')}</p>
        <div className="flex justify-end gap-3 pt-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {t('form.cancel')}
          </Button>
          <Button type="submit" isLoading={invite.isPending}>
            {t('form.send')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

export default AdministratorsPage
