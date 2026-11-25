// One of the planner's ideas for someone who said what they have, not what
// they want: a problem in their place, wired to the app that solves it. The
// landing plays a row of them as they arrive, a light running down each wire
// from the problem to its app; a new project shows one, lit, as a hint of
// what the planner will offer.

export default function IdeaCard({ problem, app, tag = null, className = '', style }) {
  return (
    <div className={`idea-card ${className}`.trim()} style={style}>
      <p className="idea-problem">
        {problem}
        <span className="idea-wire" aria-hidden="true">
          <span className="idea-spark" />
        </span>
      </p>
      <p className="idea-app">{app}</p>
      {tag ? <span className="idea-tag">{tag}</span> : null}
    </div>
  );
}
