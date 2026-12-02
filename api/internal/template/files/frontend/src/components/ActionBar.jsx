import { useEffect } from 'react';
import { Portal } from './Sheet.jsx';

// A screen's main action, kept in reach at the bottom of the screen, above
// the tab bar ("Add to bag · ₹240", "Place order"). It is drawn in
// document.body, never inside the page, and the page leaves room for it.
//
//   <ActionBar>
//     <button className="button button--block" type="button" onClick={add}>{t('item.add')}</button>
//   </ActionBar>

export default function ActionBar({ children }) {
  useEffect(() => {
    document.body.classList.add('has-actionbar');
    return () => document.body.classList.remove('has-actionbar');
  }, []);
  return (
    <Portal>
      <div className="actionbar">
        <div className="actionbar__inner">{children}</div>
      </div>
    </Portal>
  );
}
