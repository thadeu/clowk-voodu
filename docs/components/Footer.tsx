import Link from 'next/link';

export default function Footer() {
  return (
    <footer className="border-t border-voodu-line py-10 pb-14 text-voodu-fg-mute font-mono text-[12.5px]">
      <div className="max-w-[1180px] mx-auto px-5 sm:px-8 md:px-10 lg:px-14 flex flex-wrap justify-between items-center gap-4">
        <div className="flex items-center gap-2.5">
          <img src="/icons/mono-white-512.png" alt="Voodu icon" className="w-10 h-10" />

          <span>
            voodu — self-hosted deploys, Elastic License 2.0. A{' '}
            <a href="https://clowk.in/voodu/" className="text-voodu-fg hover:underline">
              Clowk
            </a>{' '}
            product.
          </span>
        </div>
        <div className="flex flex-wrap gap-x-5 gap-y-2">
          <a
            href="https://github.com/thadeu/clowk-voodu"
            target="_blank"
            rel="noreferrer"
            className="hover:text-voodu-fg transition-colors"
          >
            GitHub
          </a>
          <a
            href="https://github.com/thadeu/clowk-voodu/releases"
            target="_blank"
            rel="noreferrer"
            className="hover:text-voodu-fg transition-colors"
          >
            Releases
          </a>
          <a href="/docs" className="hover:text-voodu-fg transition-colors">
            Docs
          </a>
          <a
            href="https://github.com/thadeu/voodu-caddy"
            target="_blank"
            rel="noreferrer"
            className="hover:text-voodu-fg transition-colors"
          >
            Plugins
          </a>
          <Link href="/privacy/" className="hover:text-voodu-fg transition-colors">
            Privacy
          </Link>
          <Link href="/terms/" className="hover:text-voodu-fg transition-colors">
            Terms
          </Link>
        </div>
      </div>
    </footer>
  );
}
