import { contract } from '../utils/contract'
import { problemMessage } from '../utils/problem'
import { useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Mail, ArrowLeft, CheckCircle2 } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { InviteOnlyNote } from '../components/InviteOnlyNote'

export default function ResendVerificationPage() {
  const { t } = useTranslation(['auth', 'common']);
  const [searchParams] = useSearchParams();
  const clientId = searchParams.get('client_id');
  const [email, setEmail] = useState('');
  const [isLoading, setIsLoading] = useState(false);
  const [status, setStatus] = useState<'idle' | 'success' | 'error'>('idle');
  const [message, setMessage] = useState('');
  const [inviteOnly, setInviteOnly] = useState<{ contact?: string } | null>(null);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setIsLoading(true);
    setStatus('idle');

    try {
      const { response, data: answered, error: data } = await contract().POST('/api/v1/email/send-verification', {
        body: clientId ? { email, client_id: clientId } : { email },
      });

      if (response.ok) {
        setInviteOnly(answered?.signup_mode === 'closed' ? { contact: answered.signup_contact } : null);
        setStatus('success');
        // The API answers alike whether or not the address has an account; show
        // the localized wording rather than its English message.
        setMessage(t('auth:resendVerification.success.message'));
      } else {
        setStatus('error');
        setMessage(problemMessage(data, t('auth:resendVerification.error.failed')));
      }
    } catch {
      setStatus('error');
      setMessage(t('auth:resendVerification.error.failed'));
    } finally {
      setIsLoading(false);
    }
  };

  return (
    <div className="min-h-screen flex items-center justify-center bg-linear-to-br from-blue-50 to-indigo-100 p-4">
      <div className="w-full max-w-md">
        <div className="bg-white rounded-2xl shadow-xl p-8">
          {/* Back Button */}
          <Link
            to="/login"
            className="inline-flex items-center text-sm text-gray-600 hover:text-gray-900 mb-6"
          >
            <ArrowLeft className="w-4 h-4 mr-1" />
            {t('auth:resendVerification.backToLogin')}
          </Link>

          {/* Header */}
          <div className="text-center mb-8">
            <div className="inline-flex items-center justify-center w-16 h-16 rounded-full bg-indigo-100 mb-4">
              <Mail className="w-8 h-8 text-indigo-600" />
            </div>
            <h1 className="text-2xl font-bold text-gray-900 mb-2">{t('auth:resendVerification.title')}</h1>
            <p className="text-gray-600">
              {t('auth:resendVerification.subtitle')}
            </p>
          </div>

          {status === 'success' ? (
            <div className="text-center py-6">
              <CheckCircle2 className="w-16 h-16 text-green-500 mx-auto mb-4" />
              <h2 className="text-xl font-semibold text-gray-900 mb-2">{t('auth:resendVerification.success.title')}</h2>
              <p className="text-gray-600 mb-6">{message}</p>
              <p className="text-sm text-gray-500 mb-6 whitespace-pre-line">
                {t('auth:resendVerification.success.instructions')}
              </p>
              {inviteOnly && (
                <InviteOnlyNote contact={inviteOnly.contact} className="text-sm text-gray-600 mb-6" />
              )}
              <Link
                to="/login"
                className="inline-block w-full py-3 px-4 bg-indigo-600 hover:bg-indigo-700 text-white font-medium rounded-lg transition-colors"
              >
                {t('auth:verifyEmail.goToLogin')}
              </Link>
            </div>
          ) : (
            <>
              <form onSubmit={handleSubmit} className="space-y-6">
                <div>
                  <label htmlFor="email" className="block text-sm font-medium text-gray-700 mb-2">
                    {t('auth:resendVerification.emailLabel')}
                  </label>
                  <input
                    id="email"
                    type="email"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    required
                    className="w-full px-4 py-3 border border-gray-300 rounded-lg focus:ring-2 focus:ring-indigo-500 focus:border-transparent outline-hidden transition"
                    placeholder="your@email.com"
                  />
                </div>

                {status === 'error' && (
                  <div className="p-3 bg-red-50 border border-red-200 rounded-lg">
                    <p className="text-sm text-red-600">{message}</p>
                  </div>
                )}

                <button
                  type="submit"
                  disabled={isLoading}
                  className="w-full py-3 px-4 bg-indigo-600 hover:bg-indigo-700 disabled:bg-indigo-400 text-white font-medium rounded-lg transition-colors flex items-center justify-center"
                >
                  {isLoading ? (
                    <>
                      <svg
                        className="animate-spin -ml-1 mr-3 h-5 w-5 text-white"
                        xmlns="http://www.w3.org/2000/svg"
                        fill="none"
                        viewBox="0 0 24 24"
                      >
                        <circle
                          className="opacity-25"
                          cx="12"
                          cy="12"
                          r="10"
                          stroke="currentColor"
                          strokeWidth="4"
                        ></circle>
                        <path
                          className="opacity-75"
                          fill="currentColor"
                          d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
                        ></path>
                      </svg>
                      {t('auth:resendVerification.submitting')}
                    </>
                  ) : (
                    t('auth:resendVerification.submitButton')
                  )}
                </button>
              </form>

              <div className="mt-6 pt-6 border-t border-gray-200">
                <p className="text-sm text-gray-600 text-center">
                  {t('auth:resendVerification.alreadyVerified')}{' '}
                  <Link to="/login" className="text-indigo-600 hover:underline font-medium">
                    {t('auth:resendVerification.loginLink')}
                  </Link>
                </p>
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
