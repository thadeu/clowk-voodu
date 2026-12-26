import LegalPage, { legalMetadata } from '@/components/legal/LegalPage';
import TermsEn from '@/components/legal/TermsEn';

export const metadata = legalMetadata(
  'en',
  'terms',
  'Voodu — Terms of Service',
  'The terms for the Voodu console at cloud.voodu.clowk.in, Traffic Analytics and the firewall.',
);

export default function Page() {
  return (
    <LegalPage locale="en" slug="terms" title="Terms of Service" updated="Last updated: December 26, 2026">
      <TermsEn />
    </LegalPage>
  );
}
