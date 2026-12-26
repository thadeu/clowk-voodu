import LegalPage, { legalMetadata } from '@/components/legal/LegalPage';
import PrivacyEn from '@/components/legal/PrivacyEn';

export const metadata = legalMetadata(
  'en',
  'privacy',
  'Voodu — Privacy Policy',
  'What Voodu stores about the visitors of your sites and about your account, for how long, and your rights under the LGPD and the CCPA.',
);

export default function Page() {
  return (
    <LegalPage locale="en" slug="privacy" title="Privacy Policy" updated="Last updated: December 26, 2026">
      <PrivacyEn />
    </LegalPage>
  );
}
