import { problemMessage } from '../utils/problem'
import { useCallback, useState } from 'react';
import { useSearchParams, useNavigate, Link } from 'react-router';
import { Lock, Eye, EyeOff, CheckCircle2, XCircle, Loader2 } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { contract } from '../utils/contract'
import { useLoad } from '../utils/useLoad';

/** What every tenant asks of a password; a tenant may ask for more. */
const LEAST_PASSWORD_LENGTH = 8

export default function ResetPasswordPage() {
  const { t } = useTranslation(['password', 'common']);
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const token = searchParams.get('token');
  // The application the mail was asked from: asking for another one names it
  // again, since it tells which tenant's account of this address is meant.
  const clientId = searchParams.get('client_id');

  const [isValidating, setIsValidating] = useState(true);
  const [isTokenValid, setIsTokenValid] = useState(false);
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [showConfirmPassword, setShowConfirmPassword] = useState(false);
  const [isLoading, setIsLoading] = useState(false);
  const [isSuccess, setIsSuccess] = useState(false);
  const [error, setError] = useState('');
  // A recovery link an administrator made: what else using it takes away is said before.
  const [recovers, setRecovers] = useState(false);
  const [passwordLength, setPasswordLength] = useState(LEAST_PASSWORD_LENGTH);

  // Validate token on mount
  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        if (!token) {
          setIsValidating(false);
          setError(t('password:reset.errors.invalidLink'));
          return;
        }
        const { response, data, error: refusal } = await contract().GET('/api/v1/email/verify-reset-token', {
          params: { query: { token } },
          signal,
        });
        if (signal.aborted) return;
        if (response.ok && data?.valid) {
          setIsTokenValid(true);
          setPasswordLength(Number(data.password_min_length) || LEAST_PASSWORD_LENGTH);
          setRecovers(data.recovery === true);
        } else if (refusal?.code === 'account_suspended') {
          setError(t('auth:errors.accountSuspended'));
        } else {
          setError(problemMessage(refusal, t('password:reset.errors.tokenExpired')));
        }
        setIsValidating(false);
      },
      [token, t]
    ),
    () => {
      setError(t('password:reset.errors.serverError'));
      setIsValidating(false);
    }
  );

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');

    // Validation
    if (newPassword.length < passwordLength) {
      setError(t('password:validation.minLength', { length: passwordLength }));
      return;
    }

    if (newPassword !== confirmPassword) {
      setError(t('password:validation.mismatch'));
      return;
    }

    if (!token) {
      setError(t('password:reset.errors.invalidLink'));
      return;
    }

    setIsLoading(true);

    try {
      const { response, error: data } = await contract().POST('/api/v1/email/reset-password', {
        body: { token, new_password: newPassword },
      });

      if (response.ok) {
        setIsSuccess(true);
        setTimeout(() => {
          navigate('/login');
        }, 3000);
      } else if (data?.code === 'password_too_short') {
        // The length can have been raised since the link was checked; the
        // refusal carries the one in force.
        const inForce = Number(data.min_length) || passwordLength;
        setPasswordLength(inForce);
        setError(t('password:validation.minLength', { length: inForce }));
      } else if (data?.code === 'password_breached') {
        setError(t('auth:validation.passwordBreached'));
      } else if (data?.code === 'account_suspended') {
        setError(t('auth:errors.accountSuspended'));
      } else {
        setError(problemMessage(data, t('password:reset.errors.resetFailed')));
      }
    } catch {
      setError(t('password:reset.errors.serverError'));
    } finally {
      setIsLoading(false);
    }
  };

  if (isValidating) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-linear-to-br from-blue-50 to-indigo-100">
        <div className="text-center">
          <Loader2 className="w-12 h-12 text-indigo-600 animate-spin mx-auto mb-4" />
          <p className="text-gray-600">{t('password:reset.verifying')}</p>
        </div>
      </div>
    );
  }

  if (!isTokenValid) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-linear-to-br from-blue-50 to-indigo-100 p-4">
        <div className="w-full max-w-md">
          <div className="bg-white rounded-2xl shadow-xl p-8 text-center">
            <XCircle className="w-16 h-16 text-red-500 mx-auto mb-4" />
            <h2 className="text-xl font-semibold text-gray-900 mb-2">{t('password:reset.invalidToken.title')}</h2>
            <p className="text-gray-600 mb-6">{error}</p>
            <div className="space-y-3">
              <Link
                to={clientId ? `/forgot-password?client_id=${encodeURIComponent(clientId)}` : '/forgot-password'}
                className="inline-block w-full py-3 px-4 bg-red-600 hover:bg-red-700 text-white font-medium rounded-lg transition-colors"
              >
                {t('password:reset.invalidToken.requestAgain')}
              </Link>
              <Link
                to="/login"
                className="inline-block w-full py-3 px-4 border border-gray-300 hover:bg-gray-50 text-gray-700 font-medium rounded-lg transition-colors"
              >
                {t('password:reset.invalidToken.goToLogin')}
              </Link>
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (isSuccess) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-linear-to-br from-blue-50 to-indigo-100 p-4">
        <div className="w-full max-w-md">
          <div className="bg-white rounded-2xl shadow-xl p-8 text-center">
            <CheckCircle2 className="w-16 h-16 text-green-500 mx-auto mb-4" />
            <h2 className="text-xl font-semibold text-gray-900 mb-2">{t('password:reset.success.title')}</h2>
            <p className="text-gray-600 mb-6 whitespace-pre-line">
              {t('password:reset.success.message')}
              <br />
              {t('password:reset.success.redirect')}
            </p>
            <Link
              to="/login"
              className="inline-block w-full py-3 px-4 bg-indigo-600 hover:bg-indigo-700 text-white font-medium rounded-lg transition-colors"
            >
              {t('password:reset.success.goToLogin')}
            </Link>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="min-h-screen flex items-center justify-center bg-linear-to-br from-blue-50 to-indigo-100 p-4">
      <div className="w-full max-w-md">
        <div className="bg-white rounded-2xl shadow-xl p-8">
          {/* Header */}
          <div className="text-center mb-8">
            <div className="inline-flex items-center justify-center w-16 h-16 rounded-full bg-red-100 mb-4">
              <Lock className="w-8 h-8 text-red-600" />
            </div>
            <h1 className="text-2xl font-bold text-gray-900 mb-2">{t('password:reset.title')}</h1>
            <p className="text-gray-600">{recovers ? t('password:reset.recovery') : t(searchParams.has('first_proof') ? 'password:reset.firstProof' : 'password:reset.subtitle')}</p>
          </div>

          <form onSubmit={handleSubmit} className="space-y-6">
            {/* New Password */}
            <div>
              <label htmlFor="newPassword" className="block text-sm font-medium text-gray-700 mb-2">
                {t('password:reset.newPasswordLabel')}
              </label>
              <div className="relative">
                <input
                  id="newPassword"
                  type={showPassword ? 'text' : 'password'}
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  required
                  className="w-full px-4 py-3 pr-12 border border-gray-300 rounded-lg focus:ring-2 focus:ring-red-500 focus:border-transparent outline-hidden transition"
                  placeholder={t('password:reset.newPasswordPlaceholder', { length: passwordLength })}
                  minLength={passwordLength}
                />
                <button
                  type="button"
                  onClick={() => setShowPassword(!showPassword)}
                  className="absolute right-3 top-1/2 -translate-y-1/2 text-gray-500 hover:text-gray-700"
                >
                  {showPassword ? <EyeOff className="w-5 h-5" /> : <Eye className="w-5 h-5" />}
                </button>
              </div>
            </div>

            {/* Confirm Password */}
            <div>
              <label
                htmlFor="confirmPassword"
                className="block text-sm font-medium text-gray-700 mb-2"
              >
                {t('password:reset.confirmPasswordLabel')}
              </label>
              <div className="relative">
                <input
                  id="confirmPassword"
                  type={showConfirmPassword ? 'text' : 'password'}
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                  required
                  className="w-full px-4 py-3 pr-12 border border-gray-300 rounded-lg focus:ring-2 focus:ring-red-500 focus:border-transparent outline-hidden transition"
                  placeholder={t('password:reset.confirmPasswordPlaceholder')}
                />
                <button
                  type="button"
                  onClick={() => setShowConfirmPassword(!showConfirmPassword)}
                  className="absolute right-3 top-1/2 -translate-y-1/2 text-gray-500 hover:text-gray-700"
                >
                  {showConfirmPassword ? <EyeOff className="w-5 h-5" /> : <Eye className="w-5 h-5" />}
                </button>
              </div>
            </div>

            {/* Password Requirements */}
            <div className="bg-gray-50 border border-gray-200 rounded-lg p-4">
              <p className="text-sm text-gray-700 font-medium mb-2">{t('password:reset.requirements.title')}</p>
              <ul className="text-sm text-gray-600 space-y-1">
                <li className={newPassword.length >= passwordLength ? 'text-green-600' : ''}>
                  {t('password:reset.requirements.minLength', { length: passwordLength })}
                </li>
                <li className={newPassword === confirmPassword && newPassword ? 'text-green-600' : ''}>
                  {t('password:reset.requirements.match')}
                </li>
              </ul>
            </div>

            {error && (
              <div className="p-3 bg-red-50 border border-red-200 rounded-lg">
                <p className="text-sm text-red-600">{error}</p>
              </div>
            )}

            <button
              type="submit"
              disabled={isLoading}
              className="w-full py-3 px-4 bg-red-600 hover:bg-red-700 disabled:bg-red-400 text-white font-medium rounded-lg transition-colors flex items-center justify-center"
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
                  {t('password:reset.submitting')}
                </>
              ) : (
                t('password:reset.submitButton')
              )}
            </button>
          </form>

          <div className="mt-6 pt-6 border-t border-gray-200 text-center">
            <p className="text-sm text-gray-500 whitespace-pre-line">
              {t('password:reset.success.securityNote')}
            </p>
          </div>
        </div>
      </div>
    </div>
  );
}
