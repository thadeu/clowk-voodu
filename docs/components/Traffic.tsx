import type { ReactNode } from 'react';
import Link from 'next/link';

import TrafficShot from './TrafficShot';

const analytics = [
  {
    tag: 'who',
    h: 'Visitors, countries, devices',
    p: 'A world map, unique visitors per day, browsers and systems. No script on your pages and no cookie.',
  },
  {
    tag: 'what',
    h: 'Hosts, paths, responses',
    p: 'Every answer split into 2xx, 3xx, 4xx and 5xx. Click a host, a country or a status, and the whole page follows.',
  },
  {
    tag: 'where it lives',
    h: 'On your servers',
    p: 'Caddy already sees each request, so nothing is sent to a third party. Query strings are never stored, and IPs are deleted after 24 hours.',
  },
];

const waf = [
  {
    tag: 'rules',
    h: 'Allow, block, slow down, record',
    p: 'Match by IP, country, path, method or browser. One rule can cover every server, or a single host.',
  },
  {
    tag: 'ready-made',
    h: 'Protections behind a switch',
    p: 'Scanner paths, attack tools, too many requests, a sign-in guard, and a lock that only lets Cloudflare through.',
  },
  {
    tag: 'no surprises',
    h: 'Test it before it blocks',
    p: 'See what a rule would have caught in the last 24 hours, then let it only record. If one goes wrong, vd waf off stops them all.',
  },
];

export default function Traffic() {
  return (
    <section id="traffic" className="py-24 border-t border-voodu-line">
      <div className="max-w-[1180px] mx-auto px-5 sm:px-8 md:px-10 lg:px-14">
        <div className="font-mono text-[12px] tracking-[0.08em] uppercase text-mint-400 mb-3.5">{'// traffic'}</div>
        <h2 className="font-sans font-semibold text-[clamp(28px,4vw,44px)] tracking-[-0.025em] leading-[1.05] mb-4 text-balance text-white">
          See who arrives. Decide who gets in.
        </h2>
        <p className="text-voodu-fg-dim max-w-[62ch] text-[17px] mb-10">
          The console reads the requests that already go through your ingress and puts every server on one page. The
          firewall runs in the same place, before a request reaches your app.
        </p>

        <TrafficShot screen="analytics" />

        <Cards items={analytics} />

        <h3 className="font-sans font-semibold text-[clamp(22px,3vw,30px)] tracking-[-0.02em] leading-[1.1] mt-20 mb-3 text-balance text-white">
          A firewall you can read.
        </h3>
        <p className="text-voodu-fg-dim max-w-[62ch] text-[16px] mb-8">
          Each rule is one sentence: when this matches, do that. Beside it, how many requests it caught today.
        </p>

        <TrafficShot screen="waf" />

        <Cards items={waf} />

        <div className="mt-10 flex flex-wrap items-center gap-3">
          <DocsLink href="/docs/console/traffic">Set up Traffic →</DocsLink>
          <DocsLink href="/docs/console/waf">Write a WAF rule →</DocsLink>
        </div>
      </div>
    </section>
  );
}

function Cards({ items }: { items: { tag: string; h: string; p: string }[] }) {
  return (
    <div className="grid grid-cols-1 md:grid-cols-3 gap-3 mt-8">
      {items.map((c) => (
        <div key={c.tag} className="border border-voodu-line rounded-xl px-5 py-4.5 bg-white/[0.01]">
          <div className="font-mono text-[10.5px] text-mint-400 tracking-[0.08em] uppercase mb-2">{c.tag}</div>
          <h4 className="m-0 mb-1.5 font-sans font-semibold text-[17px] tracking-[-0.01em] text-white">{c.h}</h4>
          <p className="m-0 text-voodu-fg-dim text-[13.5px] leading-[1.55]">{c.p}</p>
        </div>
      ))}
    </div>
  );
}

function DocsLink({ href, children }: { href: string; children: ReactNode }) {
  return (
    <Link
      href={href}
      className="inline-flex items-center gap-2 px-4 py-3 rounded-[10px] border border-voodu-line text-voodu-fg font-mono text-[13px] whitespace-nowrap hover:border-voodu-line-strong hover:text-mint-400 transition-colors"
    >
      {children}
    </Link>
  );
}
