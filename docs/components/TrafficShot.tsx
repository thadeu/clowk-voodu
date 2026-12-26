const screens = {
  analytics: {
    desktop: { src: '/traffic/analytics.webp', width: 2000, height: 1918 },
    mobile: { src: '/traffic/analytics-mobile.webp', width: 780, height: 1372 },
    alt: 'Traffic Analytics in the Voodu console: requests by response over the last 24 hours and a world map of where they come from',
    caption: 'Console → Traffic → Analytics, with sample data',
  },
  waf: {
    desktop: { src: '/traffic/waf.webp', width: 2000, height: 1742 },
    mobile: { src: '/traffic/waf-mobile.webp', width: 780, height: 1248 },
    alt: 'Traffic WAF in the Voodu console: a list of rules that allow, block, slow down or only record, with the matches of each one',
    caption: 'Console → Traffic → WAF, with sample data',
  },
};

/* A phone gets its own picture: the desktop one, shrunk to 350px, cannot be read. */
export default function TrafficShot({ screen }: { screen: keyof typeof screens }) {
  const { desktop, mobile, alt, caption } = screens[screen];

  return (
    <figure className="m-0">
      <picture>
        <source media="(max-width: 640px)" srcSet={mobile.src} width={mobile.width} height={mobile.height} />
        <img
          src={desktop.src}
          width={desktop.width}
          height={desktop.height}
          loading="lazy"
          alt={alt}
          className="block w-full h-auto m-0 rounded-2xl border border-voodu-line"
        />
      </picture>
      <figcaption className="mt-3 text-voodu-fg-mute text-[12.5px] font-mono">{caption}</figcaption>
    </figure>
  );
}
