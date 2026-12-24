import { CheckCircle2, CircleAlert, Cpu } from 'lucide-react';
import type { ReactNode } from 'react';
import type { Info, Inspection, LocalOptions } from '../api';
import { formatBytes } from '../format';
import { computer, margin, matches, sameLayout, suggest, summary, type Computer } from '../recommend';

export function Advice({
  title, warning, onUse, action = 'Use suggestion', children,
}: {
  title: string;
  warning?: boolean;
  onUse?: () => void;
  action?: string;
  children: ReactNode;
}) {
  const Icon = warning ? CircleAlert : onUse ? Cpu : CheckCircle2;
  return (
    <div className="flex items-center gap-3 rounded-lg bg-bg-surface px-3 py-2 text-xs">
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <strong className="flex items-center gap-1.5 font-semibold">
          <Icon className={`size-3.5 shrink-0 ${warning ? 'text-warning' : onUse ? 'text-fg-muted' : 'text-success'}`} />
          {title}
        </strong>
        {children}
      </div>
      {onUse && <button className="btn btn-secondary shrink-0" type="button" onClick={onUse}>{action}</button>}
    </div>
  );
}

export function MemoryUse({ bytes, pc }: { bytes: number; pc: Computer }) {
  const over = !!pc.limit && bytes > pc.limit;
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-baseline justify-between gap-x-2 text-xs text-fg-muted">
        <span className={over ? 'font-medium text-warning' : ''}>
          {over ? 'Over budget' : pc.limit && bytes > pc.target ? 'Current estimate · tight fit' : 'Current estimate'}
        </span>
        <span className="tabular">
          {formatBytes(bytes) || 'Unknown'}{pc.limit ? ` of ${formatBytes(pc.limit)} ${pc.label}` : ` · ${pc.issue}`}
        </span>
      </div>
      {pc.limit > 0 && bytes > 0 && (
        <div className="h-1 overflow-hidden rounded-full bg-bg-elevated">
          <div className={`h-full rounded-full ${bytes > pc.target ? 'bg-warning' : 'bg-fg-dim'}`}
            style={{ width: `${Math.min(100, 100 * bytes / pc.limit)}%` }} />
        </div>
      )}
    </div>
  );
}

export function ModelAdvice({ model, options, info, bytes, onUse }: {
  model: Inspection;
  options: LocalOptions;
  info?: Info;
  bytes: number;
  onUse: (patch: Partial<LocalOptions>) => void;
}) {
  const pc = computer(info, options.backend || info?.backend || 'cpu');
  const s = suggest(model, options, info);
  const over = s?.fit === 'over';
  const selected = s && !over && matches(s, options);
  const status = over ? `Above the limit on ${pc.name}` : s?.fit === 'tight' ? 'Tight fit' : 'Suggested';
  const cache = s && !over && model.can_pack && !sameLayout(s.tuning, options);
  return (
    <div className="flex flex-col gap-2.5 [@media(max-height:460px)]:gap-1.5">
      <MemoryUse bytes={bytes} pc={pc} />
      {s && (
        <Advice
          title={over ? status : `${status} for ${pc.name}${selected ? ' · selected' : ''}`}
          warning={s.fit !== 'comfortable'}
          onUse={!over && !selected ? () => onUse(s.tuning) : undefined}
        >
          <span className="text-fg-muted">{summary(model, s)}{!selected && ` · ≈ ${formatBytes(s.bytes)}`}</span>
          <span className="hint">
            {margin(s.bytes, pc)}
            {over && (model.image_generation && options.backend === 'cpu' && info?.gpu ? ' Try GPU under Advanced.'
              : options.assistant || options.mtp ? ' Try turning off speculative decoding.' : ' Try a smaller model.')}
            {cache && ' May cache new weights on disk.'}
          </span>
        </Advice>
      )}
      {options.mtp && !model.predictor_bytes && <span className="hint">The predictor needs additional memory beyond this estimate.</span>}
    </div>
  );
}
