import ReactMarkdown, { defaultUrlTransform } from 'react-markdown';
import remarkGfm from 'remark-gfm';

// The planner's words and its specs are Markdown written by a model, so they
// are rendered safely: raw HTML is dropped, never rendered (no rehype-raw);
// links keep only safe schemes (react-markdown's own transform) and open in a
// new tab; images are not loaded, their alt text stands in their place.

const components = {
  a({ node, href, children, ...rest }) {
    const external = typeof href === 'string' && /^https?:\/\//i.test(href);
    return (
      <a href={href} {...rest} {...(external ? { target: '_blank', rel: 'noopener noreferrer nofollow' } : {})}>
        {children}
      </a>
    );
  },
  img({ alt }) {
    return alt ? <span className="md-img">[{alt}]</span> : null;
  },
  table({ node, children, ...rest }) {
    return (
      <div className="md-table">
        <table {...rest}>{children}</table>
      </div>
    );
  },
};

export default function Markdown({ children, className = '' }) {
  return (
    <div className={`md ${className}`}>
      <ReactMarkdown remarkPlugins={[remarkGfm]} skipHtml urlTransform={defaultUrlTransform} components={components}>
        {children ?? ''}
      </ReactMarkdown>
    </div>
  );
}
