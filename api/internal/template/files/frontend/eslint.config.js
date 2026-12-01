import globals from 'globals';
import reactHooks from 'eslint-plugin-react-hooks';

// The checks `npm run lint` runs, and `sh .rak/tc.sh check` with it: what
// passes the build and the tests and still breaks a screen, or a language.
//
// - no-undef: a name used and never given, an import left out among them
//   (`allPages is not defined`), in code and in JSX (<AllPages />);
// - no-use-before-define: a name read before the line that gives it;
// - the rules of hooks: a hook called in a condition, a loop or after a
//   return; and the deps of useEffect, useCallback, useMemo and useLoad, a
//   warning;
// - a name the browser has (name, status, event, confirm…) used as if the
//   code had given it: say window.name, or give it;
// - words/in-the-table: words a person reads written into a component, in
//   place of a row of i18n/words.js shown with t('id').
//
// A line that must break a rule says so and why:
//   // eslint-disable-next-line words/in-the-table -- the shop's own name

// What a person reads in JSX: its text, and these attributes.
const READ = new Set(['aria-label', 'title', 'placeholder', 'alt', 'label']);
const LETTERS = /\p{L}/u;

const words = {
  rules: {
    'in-the-table': {
      meta: {
        type: 'problem',
        messages: {
          text: 'Put "{{text}}" in i18n/words.js, a row in every language, and show it with t(\'its.id\').',
        },
      },
      create(context) {
        function report(node, text) {
          const said = text.trim().replace(/\s+/g, ' ');
          context.report({
            node,
            messageId: 'text',
            data: { text: said.length > 40 ? `${said.slice(0, 40)}…` : said },
          });
        }
        // A string a container shows: {'Save'}, {busy ? 'Saving…' : 'Save'},
        // {error && 'It failed'}.
        function shown(node) {
          let child = node;
          let parent = node.parent;
          while (
            (parent.type === 'ConditionalExpression' && parent.test !== child) ||
            (parent.type === 'LogicalExpression' && parent.right === child)
          ) {
            child = parent;
            parent = parent.parent;
          }
          if (parent.type !== 'JSXExpressionContainer') return false;
          const owner = parent.parent;
          return owner.type !== 'JSXAttribute' || READ.has(owner.name.name);
        }
        return {
          JSXText(node) {
            if (LETTERS.test(node.value)) report(node, node.value);
          },
          JSXAttribute(node) {
            if (READ.has(node.name.name) && node.value?.type === 'Literal' && LETTERS.test(String(node.value.value))) {
              report(node.value, String(node.value.value));
            }
          },
          Literal(node) {
            if (typeof node.value === 'string' && LETTERS.test(node.value) && shown(node)) report(node, node.value);
          },
          TemplateLiteral(node) {
            const text = node.quasis.map((q) => q.value.cooked).join(' ');
            if (LETTERS.test(text) && shown(node)) report(node, text);
          },
        };
      },
    },
  },
};

// The browser's names a page should not use as if it had given them.
const CONFUSING = [
  'addEventListener',
  'blur',
  'close',
  'closed',
  'confirm',
  'defaultStatus',
  'event',
  'external',
  'find',
  'focus',
  'frameElement',
  'frames',
  'history',
  'innerHeight',
  'innerWidth',
  'length',
  'location',
  'locationbar',
  'menubar',
  'moveBy',
  'moveTo',
  'name',
  'onblur',
  'onerror',
  'onfocus',
  'onload',
  'onresize',
  'onunload',
  'open',
  'opener',
  'outerHeight',
  'outerWidth',
  'pageXOffset',
  'pageYOffset',
  'parent',
  'print',
  'removeEventListener',
  'resizeBy',
  'resizeTo',
  'screen',
  'screenLeft',
  'screenTop',
  'screenX',
  'screenY',
  'scroll',
  'scrollbars',
  'scrollBy',
  'scrollTo',
  'scrollX',
  'scrollY',
  'self',
  'status',
  'statusbar',
  'stop',
  'toolbar',
  'top',
].map((name) => ({ name, message: `Use window.${name}, or give ${name} a value first.` }));

export default [
  { ignores: ['dist/', 'node_modules/', 'coverage/'] },
  {
    files: ['**/*.{js,jsx}'],
    languageOptions: {
      ecmaVersion: 'latest',
      sourceType: 'module',
      globals: { ...globals.browser },
      parserOptions: { ecmaFeatures: { jsx: true } },
    },
    linterOptions: { reportUnusedDisableDirectives: 'off' },
    plugins: { 'react-hooks': reactHooks, words },
    rules: {
      'no-undef': 'error',
      'no-use-before-define': ['error', { functions: false, classes: true, variables: false }],
      'no-restricted-globals': ['error', ...CONFUSING],
      'no-dupe-keys': 'error',
      'no-dupe-args': 'error',
      'no-const-assign': 'error',
      'no-import-assign': 'error',
      'no-func-assign': 'error',
      'no-unsafe-optional-chaining': 'error',
      'no-unreachable': 'error',
      'valid-typeof': 'error',
      'react-hooks/rules-of-hooks': 'error',
      'react-hooks/exhaustive-deps': ['warn', { additionalHooks: '^useLoad$' }],
      'words/in-the-table': 'error',
    },
  },
  {
    // Tests, their setup and the tools' own configuration: Node's and
    // vitest's names, and words of their own.
    files: ['**/*.test.{js,jsx}', 'src/test/**', '*.config.js'],
    languageOptions: { globals: { ...globals.node, ...globals.vitest } },
    rules: { 'words/in-the-table': 'off' },
  },
];
