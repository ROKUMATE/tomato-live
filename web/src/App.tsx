import { Home } from './home/Home'
import { pageOf, usePath } from './lib/router'
import { Login } from './login/Login'
import { OpsPage } from './ops/Ops'
import { BoardPage } from './restaurant/BoardPage'
import { RiderPage } from './rider/RiderPage'
import { Tracking } from './tracking/Tracking'
import { Column, Message, useTitle } from './ui/Page'

export function App() {
  const page = pageOf(usePath())
  switch (page.name) {
    case 'home':
      return <Home />
    case 'login':
      return <Login />
    case 'order':
      return <Tracking key={page.id} id={page.id} />
    case 'demo':
      return <Later title="The demo is not built yet" />
    case 'rider':
      return <RiderPage />
    case 'restaurant':
      return <BoardPage />
    case 'ops':
      return <OpsPage />
    case 'nothing':
      return <Later title="There is nothing here" />
  }
}

/** Until the next step builds these screens. */
function Later({ title }: { title: string }) {
  useTitle(`${title} · Tomato`)
  return (
    <Column>
      <Message title={title}>
        <a href="/" className="inline-flex min-h-11 items-center text-18 font-bold underline decoration-2 underline-offset-[5px]">
          To the start page
        </a>
      </Message>
    </Column>
  )
}
