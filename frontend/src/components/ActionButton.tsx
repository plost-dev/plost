import type { ButtonHTMLAttributes, ComponentProps, InputHTMLAttributes, ReactNode } from "react"
import { Link } from "@tanstack/react-router"
import { UIIcon } from "./UIIcon"

function actionVariant(className: string) {
  if (/btn-primary/.test(className)) return "primary"
  if (/btn-danger|text-red/.test(className)) return "danger"
  return /btn-ghost/.test(className) ? "ghost" : "secondary"
}

export function ButtonSpinner({ className = "" }: { className?: string }) {
  return <svg className={`button-spinner ${className}`.trimEnd()} viewBox="0 0 24 24" fill="none" aria-hidden="true">
    <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="2.5" opacity=".25"/>
    <path d="M12 3a9 9 0 0 1 9 9" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round"/>
  </svg>
}

export function ActionButton({icon,className="",type="button",children,loading=false,disabled,...props}:ButtonHTMLAttributes<HTMLButtonElement> & {icon?:string;loading?:boolean}) {
  const variant = actionVariant(className)
  // Text actions stay text-only; an explicit icon is the content of icon-only controls.
  const glyph=children == null ? icon : undefined
  const iconOnly = children == null && !!(glyph || loading)
  return <button {...props} type={type} disabled={disabled || loading} aria-busy={loading || undefined} data-variant={variant} className={`squircle ui-action${iconOnly ? " ui-icon-button" : ""} ${className}`}>
    {loading ? <ButtonSpinner/> : glyph ? <UIIcon name={glyph}/> : null}{children}
  </button>
}

type ActionLinkProps = Omit<ComponentProps<typeof Link>, "children" | "params" | "search"> & {
  icon?: string
  children?: ReactNode
  params?: Record<string, string>
  search?: Record<string, unknown>
}

export function ActionLink({icon,className="",children,...props}:ActionLinkProps) {
  const linkProps = props as ComponentProps<typeof Link>
  return <Link {...linkProps} data-variant={actionVariant(className)} className={`squircle ui-action ${className}`}>
    {icon && children == null ? <UIIcon name={icon}/> : null}{children}
  </Link>
}

/** `loading` replaces the label with a spinner of the same width while the chosen file is sent. */
export function ActionUpload({icon,className="",children,loading=false,disabled,...props}:InputHTMLAttributes<HTMLInputElement> & {icon?:string;loading?:boolean}) {
  return <label data-variant={actionVariant(className)} aria-busy={loading || undefined} className={`squircle ui-action${loading ? " is-spinning" : ""} ${className}`}>
    {loading ? <ButtonSpinner/> : icon && children == null ? <UIIcon name={icon}/> : null}{children}<input {...props} disabled={disabled || loading} type="file" className="sr-only"/>
  </label>
}
