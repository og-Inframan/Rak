// Skeletons: the shape of what is loading, drawn while it loads, in place of
// a spinner. Use the one shaped like the screen that comes, so nothing jumps
// when it arrives: a list's rows, a grid's cards, a detail page's picture and
// lines. States.jsx's Loading and Loaded draw them by name.
//
//   <SkeletonList rows={5} />  <SkeletonGrid count={6} />  <SkeletonDetail />
//   <Skeleton width="40%" height="1.25rem" />   one block, for a shape of your own

export function Skeleton({ width = '100%', height = '1rem', round = false, className = '' }) {
  return (
    <span
      className={`skeleton${round ? ' skeleton--round' : ''} ${className}`.trim()}
      style={{ width, height }}
      aria-hidden="true"
    />
  );
}

export function SkeletonText({ lines = 3 }) {
  return (
    <div className="skeleton-text" aria-hidden="true">
      {Array.from({ length: lines }, (_, i) => (
        <Skeleton key={i} width={i === lines - 1 ? '60%' : '100%'} />
      ))}
    </div>
  );
}

export function SkeletonList({ rows = 5 }) {
  return (
    <ul className="skeleton-list" aria-hidden="true">
      {Array.from({ length: rows }, (_, i) => (
        <li key={i} className="skeleton-list__row">
          <Skeleton width="3.5rem" height="3.5rem" className="skeleton--thumb" />
          <div className="skeleton-list__lines">
            <Skeleton width={i % 2 ? '55%' : '70%'} />
            <Skeleton width="35%" height="0.8rem" />
          </div>
        </li>
      ))}
    </ul>
  );
}

export function SkeletonGrid({ count = 6 }) {
  return (
    <div className="skeleton-grid" aria-hidden="true">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="skeleton-grid__card">
          <Skeleton height="auto" className="skeleton--media" />
          <Skeleton width="75%" />
          <Skeleton width="40%" height="0.8rem" />
        </div>
      ))}
    </div>
  );
}

export function SkeletonDetail() {
  return (
    <div className="skeleton-detail" aria-hidden="true">
      <Skeleton height="auto" className="skeleton--media" />
      <Skeleton width="65%" height="1.75rem" />
      <SkeletonText lines={3} />
      <Skeleton width="100%" height="2.75rem" />
    </div>
  );
}

export const SKELETONS = { list: SkeletonList, grid: SkeletonGrid, detail: SkeletonDetail, text: SkeletonText };
