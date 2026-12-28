import { useEffect } from 'react'
import { Routes, Route, Navigate, useLocation, useMatch, useNavigate } from 'react-router'
import { Toaster } from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { useAuthStore, selectIsAuthenticated } from '@/stores/auth'
import { useTenantStore } from '@/stores/tenant'
import Layout from '@/components/Layout'
import LoginPage from '@/pages/LoginPage'
import CallbackPage from '@/pages/CallbackPage'
import TenantSelectionPage from '@/pages/TenantSelectionPage'
import DashboardPage from '@/pages/DashboardPage'
import ClientsPage from '@/pages/ClientsPage'
import ClientCreatePage from '@/pages/ClientCreatePage'
import ClientDetailPage from '@/pages/ClientDetailPage'
import UsersPage from '@/pages/UsersPage'
import ApplicationPage from '@/pages/ApplicationPage'
import ApplicationsPage from '@/pages/ApplicationsPage'
import GroupsPage from '@/pages/GroupsPage'
import GroupPage from '@/pages/GroupPage'
import SettingsPage from '@/pages/SettingsPage'
import WebhooksPage from '@/pages/WebhooksPage'
import AuditLogsPage from '@/pages/AuditLogsPage'
import InvitationsPage from '@/pages/InvitationsPage'
import AdministratorsPage from '@/pages/AdministratorsPage'
import AgentAccessPage from '@/pages/AgentAccessPage'
import { AGENT_ACCESS, keepRequest, takeRequest } from '@/lib/agentAccess'

function App() {
  const { t } = useTranslation('common')
  const isAuthenticated = useAuthStore(selectIsAuthenticated)
  const selectedTenant = useTenantStore((state) => state.selectedTenant)
  const signingOut = useAuthStore((state) => state.signingOut)
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const agentRequest = useMatch(`${AGENT_ACCESS}:requestId`)?.params.requestId

  // Whoever an agent sent here signs in first, and then sees its request.
  useEffect(() => {
    if (!isAuthenticated) {
      keepRequest(pathname)
      return
    }
    const kept = takeRequest()
    if (kept && kept !== pathname) navigate(kept, { replace: true })
  }, [isAuthenticated, pathname, navigate])

  // Coming back to this page from the browser's history (back from Authway's
  // sign-out) restores it as it was left, still signing out.
  useEffect(() => {
    const onPageShow = (event: PageTransitionEvent) => {
      if (event.persisted && useAuthStore.getState().signingOut) useAuthStore.getState().logout()
    }
    window.addEventListener('pageshow', onPageShow)
    return () => window.removeEventListener('pageshow', onPageShow)
  }, [])

  // Leaving for Authway's sign-out: nothing to click until the page goes.
  if (signingOut) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-gray-50" role="status">
        <p className="text-gray-600">{t('signingOut')}</p>
      </div>
    )
  }

  // Step 1: Not authenticated -> Login page
  if (!isAuthenticated) {
    return (
      <>
        <Toaster position="top-right" />
        <Routes>
          <Route path="/login" element={<LoginPage />} />
          {/* Where Authway's sign-in of a console account comes back to. */}
          <Route path="/callback" element={<CallbackPage />} />
          <Route path="*" element={<Navigate to="/login" replace />} />
        </Routes>
      </>
    )
  }

  // An agent's request names no tenant: the person picks one there, whichever
  // the console is at.
  if (agentRequest) {
    return (
      <>
        <Toaster position="top-right" />
        <AgentAccessPage requestId={agentRequest} />
      </>
    )
  }

  // Who administers is about no one tenant either.
  if (pathname === '/administrators') {
    return (
      <>
        <Toaster position="top-right" />
        <AdministratorsPage />
      </>
    )
  }

  // Step 2: Authenticated but no tenant selected -> Tenant selection page
  if (!selectedTenant) {
    return (
      <>
        <Toaster position="top-right" />
        <TenantSelectionPage />
      </>
    )
  }

  // Step 3: Authenticated with tenant selected -> Main app
  return (
    <>
      <Toaster position="top-right" />
      <Layout>
        <Routes>
          <Route path="/" element={<DashboardPage />} />
          <Route path="/dashboard" element={<DashboardPage />} />
          <Route path="/clients" element={<ClientsPage />} />
          <Route path="/clients/new" element={<ClientCreatePage />} />
          <Route path="/clients/:clientId" element={<ClientDetailPage />} />
          <Route path="/users" element={<UsersPage />} />
          <Route path="/applications" element={<ApplicationsPage />} />
          <Route path="/applications/:applicationId" element={<ApplicationPage />} />
          <Route path="/groups" element={<GroupsPage />} />
          <Route path="/groups/:groupId" element={<GroupPage />} />
          <Route path="/webhooks" element={<WebhooksPage />} />
          <Route path="/audit-logs" element={<AuditLogsPage />} />
          <Route path="/invitations" element={<InvitationsPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="/login" element={<Navigate to="/dashboard" replace />} />
          <Route path="*" element={<Navigate to="/dashboard" replace />} />
        </Routes>
      </Layout>
    </>
  )
}

export default App
