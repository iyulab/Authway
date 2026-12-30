import React from 'react'

/**
 * What is at the address of a sign-in or sign-out that is over — somebody came
 * back to it, or left it open too long. Nothing went wrong, so it does not look
 * as if it had.
 */
export const FlowEnded: React.FC<{ title: string; message: string }> = ({ title, message }) => (
  <div className="min-h-screen flex items-center justify-center bg-gray-50 px-4">
    <div className="max-w-md text-center" role="status">
      <h1 className="text-2xl font-bold text-gray-900 mb-2">{title}</h1>
      <p className="text-gray-600">{message}</p>
    </div>
  </div>
)
