import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { completeSIWCLogin, startSIWCLogin } from '../../api'
import { SIWCCredentialPanel } from '../siwc-credential-panel'

vi.mock('../../api', () => ({
  startSIWCLogin: vi.fn(),
  completeSIWCLogin: vi.fn(),
}))

test('authorizes the saved channel and clears the one-time callback field', async () => {
  const authorizeUrl =
    'https://auth.openai.com/api/accounts/authorize?state=test'
  const callbackUrl = 'http://127.0.0.1:1455/auth/callback?state=test&code=once'
  vi.mocked(startSIWCLogin).mockResolvedValue(authorizeUrl)
  vi.mocked(completeSIWCLogin).mockResolvedValue(undefined)
  const user = userEvent.setup()
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <SIWCCredentialPanel channelId={64} disabled={false} />
    </QueryClientProvider>
  )

  await user.click(screen.getByRole('button', { name: 'Sign in with ChatGPT' }))
  expect(startSIWCLogin).toHaveBeenCalledWith(64, expect.anything())
  expect(
    await screen.findByRole('link', { name: 'Open ChatGPT authorization' })
  ).toHaveAttribute('href', authorizeUrl)
  await user.click(screen.getByLabelText('ChatGPT callback URL'))
  await user.paste(callbackUrl)
  await user.click(
    screen.getByRole('button', { name: 'Complete ChatGPT sign-in' })
  )
  expect(await screen.findByRole('status')).toHaveTextContent(
    'ChatGPT account authorized.'
  )
  expect(completeSIWCLogin).toHaveBeenCalledWith(
    { channelId: 64, callbackUrl },
    expect.anything()
  )
  expect(
    screen.queryByLabelText('ChatGPT callback URL')
  ).not.toBeInTheDocument()
})
