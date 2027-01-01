import { createRoot } from "react-dom/client"
import { RouterProvider } from "@tanstack/react-router"
import { getRouter } from "./router"
import { InstallDatabase } from "./components/InstallDatabase"
import { browserLocale, I18nProvider, loadLocale } from "./lib/i18n"
import "./styles/app.css"

declare module "@tanstack/react-router" {interface Register {router:ReturnType<typeof getRouter>}}
const root = createRoot(document.getElementById("root")!)
const install = document.querySelector<HTMLMetaElement>('meta[name="plost-install"]')
if (install) {
  const openDBReady = document.querySelector<HTMLMetaElement>('meta[name="plost-install-opendb"]')?.content !== "missing"
  const locale = browserLocale()
  void loadLocale(locale).then(() => {
    root.render(<I18nProvider locale={locale}><InstallDatabase limit={Number(install.content)} openDBReady={openDBReady} /></I18nProvider>)
  })
} else {
  root.render(<RouterProvider router={getRouter()} />)
}
