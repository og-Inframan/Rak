// The app's icons: 24px line icons that take the text's colour. Add an icon
// as a path of the same 24×24 grid, stroked at 1.75, and use it by name:
//
//   <Icon name="bag" />                 beside a label, which says what it is
//   <Icon name="close" label={t(…)} />  alone, its label read aloud
const PATHS = {
  home: 'M3.5 10.5 12 3.75l8.5 6.75M5.75 9v10.25h4.5V14h3.5v5.25h4.5V9',
  grid: 'M4.5 4.5h6v6h-6zM13.5 4.5h6v6h-6zM4.5 13.5h6v6h-6zM13.5 13.5h6v6h-6z',
  search: 'M10.75 17.5a6.75 6.75 0 1 0 0-13.5 6.75 6.75 0 0 0 0 13.5ZM20 20l-4.5-4.5',
  bag: 'M5.25 8.25h13.5l-1 11.5H6.25zM8.75 8.25V7a3.25 3.25 0 0 1 6.5 0v1.25',
  receipt: 'M6 3.75h12v16.5l-2.25-1.5-2.25 1.5-1.5-1.5-1.5 1.5-2.25-1.5L6 20.25zM9 8.25h6M9 11.75h6M9 15.25h3.5',
  user: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8ZM4.75 20.25a7.25 7.25 0 0 1 14.5 0',
  heart: 'M12 19.5s-7.5-4.4-7.5-10A4.25 4.25 0 0 1 12 6.9a4.25 4.25 0 0 1 7.5 2.6c0 5.6-7.5 10-7.5 10Z',
  back: 'M14.75 5.25 8 12l6.75 6.75',
  forward: 'M9.25 5.25 16 12l-6.75 6.75',
  close: 'M6 6l12 12M18 6 6 18',
  check: 'M5 12.5 9.75 17 19 7.5',
  plus: 'M12 5v14M5 12h14',
  language: 'M4 5.5h9M8.5 4v1.5c0 4-2.25 7.25-4.5 8.5M6 9.5c1.25 2 3.25 3.5 5.5 4.25M12.25 20l3.75-9 3.75 9M13.5 17h5',
  alert: 'M12 8.25v4.5M12 16.25h.01M10.3 4.4 3.2 17a2 2 0 0 0 1.7 3h14.2a2 2 0 0 0 1.7-3L13.7 4.4a2 2 0 0 0-3.4 0Z',
};

export const ICONS = Object.keys(PATHS);

export default function Icon({ name, label, size = 24, className = '' }) {
  const d = PATHS[name];
  if (!d) throw new Error(`components/Icon.jsx has no icon "${name}"`);
  return (
    <svg
      className={`icon ${className}`.trim()}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      role={label ? 'img' : undefined}
      aria-label={label || undefined}
      aria-hidden={label ? undefined : true}
      focusable="false"
    >
      <path d={d} />
    </svg>
  );
}
