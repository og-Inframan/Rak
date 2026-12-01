/**
 * The screens a how-to guide (HowTo.jsx) shows: drawings of GitHub's pages
 * and of RAK's Attach an app panel, simplified, with GitHub's own words on
 * what a person presses. Each thing the guide's pointer presses carries
 * data-target, which the player finds to move the pointer onto it, and reads
 * as pressed while `active` names it.
 */

const pressed = (active, name) => (active === name ? ' is-pressed' : '');

/** A browser's window around a GitHub page, at its address. */
function Browser({ address, children }) {
  return (
    <div className="howto-browser">
      <div className="howto-browser-bar" aria-hidden="true">
        <span className="howto-browser-dots">
          <i />
          <i />
          <i />
        </span>
        <span className="howto-browser-address">{address}</span>
      </div>
      <div className="howto-gh">{children}</div>
    </div>
  );
}

function FileRow({ folder, name }) {
  return (
    <div className="howto-gh-file">
      <span className={`howto-gh-glyph${folder ? ' is-folder' : ''}`} />
      {name}
    </div>
  );
}

/** A repository's page on GitHub, its Code menu, and the file it downloaded. */
export function GitHubRepo({ state = {}, active }) {
  return (
    <Browser address="github.com/you/your-app">
      <div className="howto-gh-head">
        <span className="howto-gh-repo">
          you / <strong>your-app</strong>
        </span>
        <span className="howto-gh-pill">Private</span>
      </div>
      <div className="howto-gh-toolbar">
        <span className="howto-gh-branch">main ▾</span>
        <span className={`howto-gh-green${pressed(active, 'code')}`} data-target="code">
          &lt;&gt; Code ▾
        </span>
      </div>
      <div className="howto-gh-files">
        <FileRow folder name="src" />
        <FileRow folder name="public" />
        <FileRow name="package.json" />
        <FileRow name="README.md" />
      </div>
      {state.menu ? (
        <div className="howto-gh-menu">
          <div className="howto-gh-menu-tabs">
            <span className="is-on">Local</span>
            <span>Codespaces</span>
          </div>
          <div className="howto-gh-menu-label">Clone</div>
          <div className="howto-gh-menu-url">https://github.com/you/your-app.git</div>
          <div className="howto-gh-menu-item">Open with GitHub Desktop</div>
          <div className={`howto-gh-menu-item is-strong${pressed(active, 'zip')}`} data-target="zip">
            ⤓ Download ZIP
          </div>
        </div>
      ) : null}
      {state.downloaded ? (
        <div className="howto-toast">
          <span className="howto-toast-check">✓</span> your-app-main.zip · 1.2 MB
        </div>
      ) : null}
    </Browser>
  );
}

/**
 * GitHub's page that makes a fine-grained token, as RAK's link opens it: its
 * top, or, `lower`, scrolled down to its repository access and its Generate
 * token button.
 */
export function GitHubToken({ state = {}, active }) {
  return (
    <Browser address="github.com/settings/personal-access-tokens/new">
      {state.lower ? (
        <div className="howto-gh-scrolled" aria-hidden="true">
          ⋮
        </div>
      ) : (
        <>
          <div className="howto-gh-title">New fine-grained personal access token</div>
          <div className="howto-gh-field">
            <span className="howto-gh-label">Token name</span>
            <span className="howto-gh-input">RAK reads your-app</span>
          </div>
          <div className="howto-gh-row">
            <div className="howto-gh-field">
              <span className="howto-gh-label">Expiration</span>
              <span className="howto-gh-input">1 day ▾</span>
            </div>
            <div className="howto-gh-field">
              <span className="howto-gh-label">Resource owner</span>
              <span className="howto-gh-input">you ▾</span>
            </div>
          </div>
        </>
      )}
      <div className="howto-gh-label">Repository access</div>
      <div className="howto-gh-radios">
        <span className="howto-gh-radio">Public repositories</span>
        <span className="howto-gh-radio">All repositories</span>
        <span className={`howto-gh-radio${state.only ? ' is-on' : ''}${pressed(active, 'only')}`} data-target="only">
          Only select repositories
        </span>
      </div>
      {state.only ? (
        <div className="howto-gh-picker-row">
          <span className={`howto-gh-input is-button${pressed(active, 'picker')}`} data-target="picker">
            Select repositories ▾
          </span>
          {state.picked ? <span className="howto-gh-chip">you/your-app ✕</span> : null}
          {state.picker ? (
            <div className="howto-gh-picker">
              <div className={`howto-gh-picker-item${pressed(active, 'repo')}`} data-target="repo">
                you/your-app
              </div>
              <div className="howto-gh-picker-item">you/old-site</div>
            </div>
          ) : null}
        </div>
      ) : null}
      <div className="howto-gh-perm">
        <span>Contents</span>
        <strong>Read-only</strong>
      </div>
      <span className={`howto-gh-green is-wide${pressed(active, 'generate')}`} data-target="generate">
        Generate token
      </span>
    </Browser>
  );
}

/** The token GitHub shows once, and its copy button. */
export function GitHubTokenMade({ state = {}, active }) {
  return (
    <Browser address="github.com/settings/personal-access-tokens">
      <div className="howto-gh-title">Fine-grained personal access tokens</div>
      <div className="howto-gh-banner">Copy your token now. GitHub won’t show it to you again.</div>
      <div className="howto-gh-token">
        <span className="howto-gh-token-text">github_pat_11ABCDEFG0…</span>
        <span className={`howto-gh-copy${pressed(active, 'copy')}`} data-target="copy">
          {state.copied ? '✓ Copied' : '⧉ Copy'}
        </span>
      </div>
      <div className="howto-gh-file">
        <span className="howto-gh-glyph" />
        RAK reads your-app · expires tomorrow
      </div>
    </Browser>
  );
}

/** RAK's Attach an app panel, as the guide fills it in. */
export function RakPanel({ state = {}, active }) {
  const zip = state.mode === 'zip';
  return (
    <div className="howto-rak">
      <div className="howto-rak-head">📎 Adapt an app you like</div>
      <div className="howto-rak-from">
        <span className={zip ? '' : 'is-on'}>On GitHub</span>
        <span className={`${zip ? 'is-on' : ''}${pressed(active, 'from-zip')}`} data-target="from-zip">
          A .zip on my computer
        </span>
      </div>
      {zip ? (
        <>
          <div className="howto-rak-label">The app’s code, as a .zip</div>
          <div className="howto-rak-file">
            <span className={`howto-rak-file-btn${pressed(active, 'file')}`} data-target="file">
              Choose file
            </span>
            <span>{state.file ? 'your-app-main.zip · 1.2 MB' : 'No file chosen'}</span>
          </div>
          <span
            className={`howto-rak-send${state.file ? '' : ' is-off'}${pressed(active, 'upload')}`}
            data-target="upload"
          >
            {state.sent ? 'Reading the code…' : 'Upload and ask the planner'}
          </span>
        </>
      ) : (
        <>
          <div className="howto-rak-label">Its GitHub address</div>
          <div className="howto-rak-input">https://github.com/you/your-app</div>
          <div className={`howto-rak-check${pressed(active, 'private')}`} data-target="private">
            <span className={`howto-rak-box${state.private ? ' is-on' : ''}`}>{state.private ? '✓' : ''}</span>
            It’s a private repository
          </div>
          {state.private ? (
            <>
              <span className={`howto-rak-link${pressed(active, 'make-token')}`} data-target="make-token">
                Make a token on GitHub ↗
              </span>
              <div className={`howto-rak-input${pressed(active, 'token')}`} data-target="token">
                {state.token ? '••••••••••••••••••••' : 'github_pat_…'}
              </div>
            </>
          ) : null}
          <span className={`howto-rak-send${pressed(active, 'attach')}`} data-target="attach">
            {state.sent ? 'Reading the app…' : 'Attach and ask the planner'}
          </span>
        </>
      )}
    </div>
  );
}

/** The screens, by the name a guide's step gives. */
export const SCENES = {
  'github-repo': GitHubRepo,
  'github-token': GitHubToken,
  'github-token-made': GitHubTokenMade,
  rak: RakPanel,
};
