import type { ReactNode } from "react"
import { Surface } from "~/components/Surface"
import { useT } from "~/lib/i18n"
import { BrandIcon, UIIcon, type BrandName } from "./UIIcon"

export function Tile({
  icon = "settings",
  brand,
  id,
  title,
  subtitle,
  titleAddon,
  actions,
  logo,
  children,
}: {
  icon?: string
  brand?: BrandName
  id?: string
  title: string
  subtitle?: string
  /** Shown right after the title, such as a link. */
  titleAddon?: ReactNode
  /** Shown at the right end of the heading, such as a switch. */
  actions?: ReactNode
  /** A brand logo in place of the icon and the title, which stays for screen readers. Drawn in the text colour, or
   *  in its own colours when `dark` names the variant for the dark theme. */
  logo?: { src: string; width: number; dark?: string }
  children: ReactNode
}) {
  const { t } = useT()
  return (
    <Surface id={id} className="settings-card scroll-mt-24 bg-white">
      <header className="settings-card-heading">
        {logo ? null : <span className="squircle settings-card-icon">{brand ? <BrandIcon name={brand}/> : <UIIcon name={icon}/>}</span>}
        <div className="settings-heading-copy min-w-0">{(() => {
          const heading = <h2 className="text-lg leading-7 font-medium text-gray-900">{logo ? <>{logo.dark ? <><img className="settings-brand-logo-color" src={logo.src} width={logo.width} alt=""/><img className="settings-brand-logo-color is-dark" src={logo.dark} width={logo.width} alt=""/></> : <span className="settings-brand-logo" aria-hidden="true" style={{width: logo.width, maskImage: `url(${logo.src})`, WebkitMaskImage: `url(${logo.src})`}}/>}<span className="sr-only">{t(title || "")}</span></> : t(title || "")}</h2>
          return titleAddon ? <div className="settings-heading-title-row">{heading}{titleAddon}</div> : heading
        })()}
        {subtitle ? <div className="mt-px text-sm leading-5 text-gray-500">{t(subtitle || "")}</div> : null}</div>
        {actions ? <div className="settings-heading-actions">{actions}</div> : null}
      </header>
      <div className="mx-6 border-b border-gray-200" />
      <div className="relative ui-card-inset">{children}</div>
    </Surface>
  )
}
