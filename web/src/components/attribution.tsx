// SPDX-License-Identifier: AGPL-3.0-only

// ecosyste.ms data is CC BY-SA 4.0: attribution is shown in the footer of
// every page, and next to each metric that comes from it.
export function Attribution({ compact = false }: { compact?: boolean }) {
  const link = (
    <>
      <a className="underline underline-offset-2" href="https://ecosyste.ms" target="_blank" rel="noreferrer noopener">
        ecosyste.ms
      </a>{' '}
      (
      <a className="underline underline-offset-2" href="https://creativecommons.org/licenses/by-sa/4.0/" target="_blank" rel="noreferrer noopener">
        CC BY-SA 4.0
      </a>
      )
    </>
  )
  if (compact) return <span className="text-xs text-muted-foreground">Data from {link}</span>
  return (
    <p className="text-xs text-muted-foreground">
      liftoss is free software (
      <a className="underline underline-offset-2" href="https://github.com/emmanuelgautier/liftoss" target="_blank" rel="noreferrer noopener">
        AGPL-3.0
      </a>
      ). Download counts come from each registry&apos;s API; dependents and some metadata from {link}.
    </p>
  )
}
