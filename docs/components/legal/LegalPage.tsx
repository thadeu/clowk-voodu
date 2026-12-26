import type { Metadata } from 'next';
import Link from 'next/link';
import Header from '@/components/Header';
import Footer from '@/components/Footer';

export type Locale = 'en' | 'pt-BR';

type Slug = 'privacy' | 'terms';

const path = (locale: Locale, slug: Slug) => (locale === 'en' ? `/${slug}/` : `/pt-br/${slug}/`);

export function legalMetadata(locale: Locale, slug: Slug, title: string, description: string): Metadata {
  return {
    title,
    description,
    alternates: {
      canonical: path(locale, slug),
      languages: { en: path('en', slug), 'pt-BR': path('pt-BR', slug) },
    },
    openGraph: { title, description, url: path(locale, slug), locale: locale === 'en' ? 'en_US' : 'pt_BR' },
  };
}

type Props = {
  locale: Locale;
  slug: Slug;
  title: string;
  updated: string;
  children: React.ReactNode;
};

const prose = [
  '[&_h2]:text-[22px] [&_h2]:font-semibold [&_h2]:text-white [&_h2]:mt-12 [&_h2]:mb-3',
  '[&_h3]:text-[17px] [&_h3]:font-semibold [&_h3]:text-white [&_h3]:mt-7 [&_h3]:mb-2',
  '[&_p]:mb-4 [&_ul]:mb-4 [&_ul]:list-disc [&_ul]:pl-5 [&_li]:mb-1.5',
  '[&_strong]:text-white [&_a]:text-mint-400 [&_a]:underline',
  '[&_blockquote]:border-l-2 [&_blockquote]:border-mint-400 [&_blockquote]:pl-4 [&_blockquote]:mb-4',
].join(' ');

/* The text is the page. Each language is written on its own and not
 * translated from strings: a legal text has to read well as a whole. */
export default function LegalPage({ locale, slug, title, updated, children }: Props) {
  const other: Locale = locale === 'en' ? 'pt-BR' : 'en';

  return (
    <>
      <Header />

      <main lang={locale} className="py-20 sm:py-24">
        <article className="max-w-[760px] mx-auto px-5 sm:px-8">
          <h1 className="font-semibold text-[clamp(32px,5vw,48px)] tracking-[-0.025em] leading-[1.05] text-white mb-3">
            {title}
          </h1>

          <p className="font-mono text-[12.5px] text-voodu-fg-mute mb-10">
            {updated} ·{' '}
            <Link href={path(other, slug)} hrefLang={other} className="text-mint-400 hover:underline">
              {locale === 'en' ? 'Em português' : 'In English'}
            </Link>
          </p>

          <div className={`text-voodu-fg-dim text-[16px] leading-[1.7] ${prose}`}>{children}</div>
        </article>
      </main>

      <Footer />
    </>
  );
}

/* A table that scrolls on its own, so a phone never scrolls the page. */
export function LegalTable({ head, rows }: { head: string[]; rows: string[][] }) {
  return (
    <div className="overflow-x-auto mb-5 rounded-[10px] border border-voodu-line">
      <table className={`w-full text-left text-[14.5px] leading-[1.5] ${head.length > 2 ? 'min-w-[520px]' : ''}`}>
        <thead>
          <tr className="border-b border-voodu-line text-white">
            {head.map((cell) => (
              <th key={cell} className="px-3.5 py-2.5 font-semibold">
                {cell}
              </th>
            ))}
          </tr>
        </thead>

        <tbody>
          {rows.map((row) => (
            <tr key={row[0]} className="border-b border-voodu-line last:border-0 align-top">
              {row.map((cell) => (
                <td key={cell} className="px-3.5 py-2.5">
                  {cell}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
