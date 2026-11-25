import { useId } from 'react';
import { usePlan } from '../../../account/AccountContext.jsx';
import Icon from '../../../components/Icon.jsx';
import { ErrorNote } from '../../../components/ui.jsx';
import { PaletteStrip, fontStack, safeColor } from './palette.jsx';

/** One palette: its colours as a sample and a strip, its name, mood and fonts. */
function Swatch({ palette, chosen, earlier, canChoose, busy, onChoose }) {
  const moodId = useId();
  const fontsId = useId();
  const c = palette.colors ?? {};
  const fonts = palette.fonts ?? {};
  const bg = safeColor(c.background);
  const text = safeColor(c.text);
  const primary = safeColor(c.primary);
  const accent = safeColor(c.accent);
  const surface = safeColor(c.surface);
  const muted = safeColor(c.muted);
  const name = palette.name || 'Palette';

  let mark = null;
  if (busy) mark = { icon: null, words: 'Choosing…', tone: 'is-busy' };
  else if (chosen) mark = { icon: 'check', words: 'Chosen', tone: 'is-chosen' };
  else if (earlier) mark = { icon: null, words: 'Chosen earlier', tone: 'is-earlier' };

  return (
    <li className="swatch-item">
      <button
        type="button"
        className={`swatch${chosen ? ' is-chosen' : ''}${earlier ? ' is-earlier' : ''}`}
        aria-pressed={chosen}
        aria-label={`${name} palette${earlier ? ', chosen earlier' : ''}`}
        aria-describedby={`${moodId} ${fontsId}`}
        disabled={!canChoose && !chosen}
        aria-disabled={!canChoose || undefined}
        aria-busy={busy || undefined}
        onClick={() => {
          if (canChoose && !chosen && !busy) onChoose?.();
        }}
      >
        <span className="swatch-sample" style={bg ? { background: bg } : undefined} aria-hidden="true">
          <span className="swatch-aa" style={{ color: text ?? undefined, fontFamily: fontStack(fonts.heading, 'Georgia, serif') }}>
            Aa
          </span>
          <span className="swatch-blocks">
            <span className="swatch-block is-primary" style={primary ? { background: primary } : undefined} />
            <span className="swatch-block is-accent" style={accent ? { background: accent } : undefined} />
            <span className="swatch-block is-surface" style={surface ? { background: surface } : undefined}>
              <span style={muted ? { background: muted } : undefined} />
            </span>
          </span>
        </span>
        <PaletteStrip colors={c} />
        <span className="swatch-words">
          <span className="swatch-name">{name}</span>
          {palette.mood ? (
            <span id={moodId} className="swatch-mood">
              {palette.mood}
            </span>
          ) : (
            <span id={moodId} hidden />
          )}
          <span id={fontsId} className="swatch-fonts">
            {fonts.heading ? (
              <span>
                <span style={{ fontFamily: fontStack(fonts.heading) }}>{fonts.heading}</span> for headings
              </span>
            ) : null}
            {fonts.body ? (
              <span>
                <span style={{ fontFamily: fontStack(fonts.body) }}>{fonts.body}</span> for text
              </span>
            ) : null}
          </span>
        </span>
        {mark ? (
          <span className={`swatch-mark ${mark.tone}`}>
            {mark.icon ? <Icon name={mark.icon} size={13} /> : null}
            {mark.words}
          </span>
        ) : null}
      </button>
    </li>
  );
}

/**
 * Three palettes to choose from (a PalettesCard): swatches only, no mock-up.
 * Tapping one chooses it, and the planner draws three designs in it. The
 * newest card can be chosen from while its plan waits for a design; the
 * palette chosen last stays marked, and one chosen before it says so.
 */
export default function PalettesCard({ item, latest, choice, chosenEarlier, canChoose, busyIndex = null, error, onChoose }) {
  const palettes = Array.isArray(item.data?.palettes) ? item.data.palettes : [];
  const titleId = useId();
  const chosenHere = choice && choice.messageId === item.id ? choice.index : -1;
  const one = usePlan()?.designs === 1;

  return (
    <section className={`pcard${latest ? '' : ' is-past'}`} aria-labelledby={titleId}>
      <div className="pcard-head">
        <h3 id={titleId} className="pcard-title">
          {latest ? 'Pick a palette' : 'Earlier palettes'}
        </h3>
        {latest && canChoose ? (
          <p className="muted small">
            {chosenHere >= 0
              ? 'Tap another to see designs in it instead.'
              : `Tap the one that feels like your business. The planner then draws ${one ? 'a design' : 'three designs'} in it.`}
          </p>
        ) : null}
      </div>
      <ul className="swatches">
        {palettes.map((palette, i) => (
          <Swatch
            key={`${palette.name}-${i}`}
            palette={palette}
            chosen={chosenHere === i}
            earlier={chosenHere !== i && chosenEarlier?.has(`${item.id}:${i}`)}
            canChoose={canChoose}
            busy={busyIndex === i}
            onChoose={() => onChoose?.(i)}
          />
        ))}
      </ul>
      <ErrorNote error={error} compact />
    </section>
  );
}
