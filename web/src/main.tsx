import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { takeTokenFromAddress } from './api/session'
import { App } from './App'
import { resume } from './demo/script'
import './theme.css'

takeTokenFromAddress()
resume()
// Pasting another link into the same tab only changes the fragment.
addEventListener('hashchange', () => {
  if (takeTokenFromAddress()) location.reload()
})

const client = new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false } } })
const root = document.getElementById('root')
if (root) {
  createRoot(root).render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <App />
      </QueryClientProvider>
    </StrictMode>,
  )
}
