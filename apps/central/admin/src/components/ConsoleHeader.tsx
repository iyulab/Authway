import React from 'react'
import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ArrowRightOnRectangleIcon, BuildingOfficeIcon, UserCircleIcon, UsersIcon } from '@heroicons/react/24/outline'
import { consoleApi, managesAdministrators } from '@/lib/api'
import LanguageSwitcher from '@/components/LanguageSwitcher'
import { accountPage as findAccountPage } from '@/lib/consoleSignIn'
import { signOut } from '@/lib/signOut'
import { consolePath } from '../config'

const item = 'flex items-center gap-2 px-3 py-2 text-sm text-gray-600 hover:text-gray-900 hover:bg-gray-100 rounded-lg transition-colors'

/** The head of the pages that are about no one tenant. */
const ConsoleHeader: React.FC = () => {
  const { t } = useTranslation('tenants')
  const { data: me } = useQuery({
    queryKey: ['console-me'],
    queryFn: () => consoleApi.me().then((res) => res.data),
  })
  // The admin key is nobody's account.
  const { data: accountPage } = useQuery({
    queryKey: ['account-page'],
    queryFn: () => findAccountPage(),
    enabled: me?.actor_type === 'console_user',
    staleTime: Infinity,
  })

  const handleLogout = async () => {
    if (!(await signOut())) window.location.href = consolePath('login')
  }

  return (
    <header className="bg-white/80 backdrop-blur-xs border-b border-gray-200">
      <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-4 flex flex-wrap items-center justify-between gap-3">
        <Link to="/" className="flex items-center gap-3">
          <span className="w-10 h-10 bg-indigo-600 rounded-lg flex items-center justify-center">
            <BuildingOfficeIcon className="h-6 w-6 text-white" />
          </span>
          <span>
            <span className="block text-xl font-bold text-gray-900">{t('header.title')}</span>
            <span className="block text-xs text-gray-500">{t('header.tagline')}</span>
          </span>
        </Link>
        <div className="flex flex-wrap items-center gap-1">
          {managesAdministrators(me) && (
            <Link to="/administrators" className={item}>
              <UsersIcon className="h-5 w-5" />
              {t('header.administrators')}
            </Link>
          )}
          {accountPage && (
            <a href={accountPage} target="_blank" rel="noopener" className={item}>
              <UserCircleIcon className="h-5 w-5" />
              {t('header.account')}
            </a>
          )}
          <LanguageSwitcher />
          <button onClick={handleLogout} className={item}>
            <ArrowRightOnRectangleIcon className="h-5 w-5" />
            {t('header.logout')}
          </button>
        </div>
      </div>
    </header>
  )
}

export default ConsoleHeader
