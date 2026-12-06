import { Fragment, useLayoutEffect, useRef } from "react"
import { useT } from "~/lib/i18n"
import { SuccessCheck } from "./SuccessCheck"
import { UIIcon } from "./UIIcon"

const STEP_ICONS = ["globe", "code", "rocket"]

/** The chosen connected steps; a check celebrates only a newly completed step. */
export function WizardSteps({ step }: { step: number }) {
  const { t } = useT()
  const previous = useRef(step)
  const advanced = step > previous.current
  // The step just reached plays its arrival (line fills, a ring is drawn round the number, the number fills in)
  // and keeps that state through later renders; going back clears it.
  const entering = useRef(0)
  if (step !== previous.current) entering.current = advanced ? step : 0
  useLayoutEffect(() => { previous.current = step }, [step])
  const labels = [t("site.step_site"), t("site.step_install"), t("site.step_done")]
  return <div className="wizard-steps" role="list" aria-label={t("site.new_title")}>
    {labels.map((label, index) => {
      const number = index + 1
      const done = number < step
      return <Fragment key={number}>
        <div role="listitem" aria-current={step === number ? "step" : undefined} aria-label={done && number !== labels.length ? `${label} · ${labels[2]}` : undefined} className={`wizard-step${step === number ? " is-active" : done ? " is-done" : ""}${step === number && entering.current === number ? " is-entering" : ""}`}>
          <span className="wizard-index shrink-0">{done ? <SuccessCheck className="wizard-success-check" animate={advanced} tone="accent" /> : <>
            {step === number ? <svg className="wizard-ring" viewBox="0 0 32 32" aria-hidden="true"><circle cx="16" cy="16" r="15" pathLength={1} /></svg> : null}{number}
          </>}</span>
          <span className="wizard-step-label min-w-0 break-words"><UIIcon name={STEP_ICONS[index]} className="wizard-step-icon" />{label}</span>
        </div>
        {number < labels.length && <div className={`wizard-line${number < step ? " is-done" : ""}`} aria-hidden="true"><span /></div>}
      </Fragment>
    })}
  </div>
}
