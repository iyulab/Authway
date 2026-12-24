import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { expect, it } from 'vitest'
import Layout from './Layout'

it.each([
  ['/groups', 'Groups'],
  ['/groups/0b1c', 'Groups'],
  ['/clients/new', 'Applications (clients)'],
])('at %s says the area is %s', (path, area) => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={[path]}>
        <Layout>page</Layout>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent(area)
})
