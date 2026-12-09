export function countryFlagSrc(code: string) {
  const raw = (code || "").trim().toLowerCase()
  const slug = !raw || raw === "zz" || raw === "a1" || raw === "(none)" || raw === "(NONE)"
    ? "xx"
    : /^[a-z]{2}(?:-[a-z0-9]+)?$/.test(raw)
      ? raw
      : "xx"
  return `/images/flags/1x1/${slug}.svg`
}

export function CountryFlag({ code, className = "" }: { code: string, className?: string, shape?: "square" }) {
  const src = countryFlagSrc(code)
  return (
    <img
      alt=""
      src={src}
      className={`country-flag ${className.includes("country-flag--") ? "" : "country-flag--square"} ${className}`.trim()}
      onError={(e) => {
        const img = e.currentTarget
        if (!img.src.endsWith("/xx.svg")) img.src = countryFlagSrc("xx")
        else img.style.visibility = "hidden"
      }}
    />
  )
}
