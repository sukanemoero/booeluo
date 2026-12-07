import { EmptyState } from '../core/ui'

/** Placeholder for areas delivered in part 2. */
export function PlannedArea({ title, text }: { title: string; text: string }) {
  return (
    <section className="page" aria-labelledby="planned-h">
      <h1 id="planned-h">{title}</h1>
      <EmptyState title="Not built yet" icon="info">
        {text}
      </EmptyState>
    </section>
  )
}
