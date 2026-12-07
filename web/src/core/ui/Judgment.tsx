// JudgmentRow: dimension, policy verdict, model verdict, adjustment and the
// model's self-reported confidence, always labelled "uncalibrated".
import type { ComparisonPair } from '../api/types'
import { StatusBadge, type Tone } from './Status'

type J = ComparisonPair['judgments'][number]

const VERDICT_TONE: Record<J['verdict'], Tone> = { likely_same: 'info', likely_different: 'neutral', inconclusive: 'pending' }

export function JudgmentRow({ j }: { j: J }) {
  return (
    <tr>
      <th scope="row">{j.dimension}</th>
      <td>
        <StatusBadge tone={VERDICT_TONE[j.verdict]} label={j.verdict.replace(/_/g, ' ')} />
      </td>
      <td className="muted">{j.model_verdict !== j.verdict ? j.model_verdict.replace(/_/g, ' ') : 'same'}</td>
      <td className="muted">{j.adjustment || '—'}</td>
      <td className="num">
        {j.confidence == null ? 'unknown' : j.confidence.toFixed(2)} <span className="muted">uncalibrated</span>
      </td>
    </tr>
  )
}

export function JudgmentTable({ judgments }: { judgments: J[] }) {
  return (
    <table className="table compact">
      <caption className="sr-only">Judgments (model confidence is uncalibrated)</caption>
      <thead>
        <tr>
          <th scope="col">Dimension</th>
          <th scope="col">Verdict</th>
          <th scope="col">Model verdict</th>
          <th scope="col">Adjustment</th>
          <th scope="col">Confidence</th>
        </tr>
      </thead>
      <tbody>
        {judgments.map((j) => (
          <JudgmentRow key={j.dimension} j={j} />
        ))}
      </tbody>
    </table>
  )
}
