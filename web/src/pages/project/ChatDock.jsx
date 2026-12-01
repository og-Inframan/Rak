import { forwardRef, useCallback, useState } from 'react';
import Icon from '../../components/Icon.jsx';

/** Where the desktop's choice to keep the chat closed is remembered, in this browser. */
export const DOCK_KEY = 'rak-project-chat';

function readClosed() {
  try {
    return window.localStorage.getItem(DOCK_KEY) === 'closed';
  } catch {
    return false;
  }
}

/**
 * Whether the chat docked beside a desktop's sections is closed to its
 * button: the customer's choice, remembered in this browser (a browser that
 * keeps nothing has it open each time).
 */
export function useDockClosed() {
  const [closed, setClosedState] = useState(readClosed);
  const setClosed = useCallback((next) => {
    setClosedState(next);
    try {
      window.localStorage.setItem(DOCK_KEY, next ? 'closed' : 'open');
    } catch {
      // Not remembered: it opens again next time.
    }
  }, []);
  return [closed, setClosed];
}

/**
 * The chat's own bar, where it can be closed: docked on a desktop, or over
 * the whole screen on a phone. The chat that is the page (a project with no
 * app yet) has none.
 */
export const ChatBar = forwardRef(function ChatBar({ place, projectName, onClose }, closeRef) {
  return (
    <div className="chat-bar">
      <span className="msg-avatar chat-bar-avatar" aria-hidden="true">
        R
      </span>
      <div className="chat-bar-words">
        <p className="chat-bar-title">Chat with the planner</p>
        {place === 'overlay' && projectName ? <p className="chat-bar-project">{projectName}</p> : null}
      </div>
      <button ref={closeRef} type="button" className="icon-btn chat-bar-close" aria-label="Close the chat" onClick={onClose}>
        <Icon name="x" size={18} />
      </button>
    </div>
  );
});

/**
 * The button the chat waits behind while it is closed: at the bottom right,
 * clear of the phone's own bars. Its light comes on when the planner has
 * answered, or waits for the customer (questions, a palette or a design to
 * pick).
 */
export const ChatFab = forwardRef(function ChatFab({ lit = null, onOpen }, ref) {
  const label = lit === 'waiting' ? 'Open the chat: the planner waits for you' : lit ? 'Open the chat: the planner answered' : 'Open the chat';
  return (
    <button ref={ref} type="button" className={`chat-fab${lit ? ' is-lit' : ''}`} aria-label={label} onClick={onOpen}>
      <Icon name="chat" size={24} />
      <span className="chat-fab-words" aria-hidden="true">
        Chat
      </span>
      {lit ? <span className="chat-fab-dot" aria-hidden="true" data-testid="chat-dot" /> : null}
    </button>
  );
});
