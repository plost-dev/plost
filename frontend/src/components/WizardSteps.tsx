import { Fragment, useLayoutEffect, useRef } from "react"
import { useT } from "~/lib/i18n"
import { SuccessCheck } from "./SuccessCheck"

/** The chosen connected steps; a check celebrates only a newly completed step. */
export function WizardSteps({ step }: { step: number }) {
  const { t } = useT()
  const previous = useRef(step)
  const advanced = step > previous.current
  useLayoutEffect(() => { previous.current = step }, [step])
  const labels = [t("site.step_site"), t("site.step_install"), t("site.step_done")]
  return <div className="wizard-steps" role="list" aria-label={t("site.new_title")}>
    {labels.map((label, index) => {
      const number = index + 1
      const done = number < step
      return <Fragment key={number}>
        <div role="listitem" aria-current={step === number ? "step" : undefined} aria-label={done && number !== labels.length ? `${label} · ${labels[2]}` : undefined} className={`wizard-step${step === number ? " is-active" : done ? " is-done" : ""}`}>
          <span className="wizard-index shrink-0">{done ? <SuccessCheck className="wizard-success-check" animate={advanced} tone="accent" /> : number}</span>
          <span className="wizard-step-label min-w-0 break-words">{label}</span>
        </div>
        {number < labels.length && <div className={`wizard-line${number < step ? " is-done" : ""}`} aria-hidden="true"><span /></div>}
      </Fragment>
    })}
  </div>
}
