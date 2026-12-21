import React, { Suspense } from 'react'

import { Metadata } from 'next'

import App from '~/app/app'
import '~/app/globals.css'
import '~/styles/styles.scss'
import 'react-datepicker/dist/react-datepicker.css'
import LoadingIndicator from '~/components/LoadingIndicator'

export default function RootLayout({
  children,
}: {
  children: React.ElementType
}) {
  return (
    <html lang="en">
      <body>
        <Suspense fallback={<LoadingIndicator />}>
          <App>{children}</App>
        </Suspense>
      </body>
    </html>
  )
}

export const metadata: Metadata = {
  title: {
    default: 'Splits Explorer (local)',
    template: '%s | Splits Explorer (local)',
  },
}
