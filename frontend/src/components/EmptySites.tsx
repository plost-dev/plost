import { Link } from "@tanstack/react-router"
import { UIIcon } from "~/components/UIIcon"
import { useT } from "~/lib/i18n"

/** No sites yet (2026-12-06): the site list's own place drawn as dashed slots; the first slot adds a site. */
export function EmptySites() {
  const { t } = useT()
  return <div className="empty-sites">
    <Link to="/sites/new" className="squircle empty-sites-slot empty-sites-add">
      <span className="squircle empty-sites-add-icon"><UIIcon name="plus" className="size-4" /></span>
      <strong>{t("添加第一个个人站点")}</strong>
      <span className="empty-sites-add-text">{t("用简洁、保护隐私的统计，更好地了解你的受众。")}</span>
    </Link>
    {[140, 100, 170].map(width => <div key={width} className="squircle empty-sites-slot" aria-hidden="true">
      <span className="empty-sites-dot" /><span className="empty-sites-line" style={{ width }} />
    </div>)}
  </div>
}
