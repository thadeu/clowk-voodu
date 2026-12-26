import LegalPage, { legalMetadata } from '@/components/legal/LegalPage';
import PrivacyPt from '@/components/legal/PrivacyPt';

export const metadata = legalMetadata(
  'pt-BR',
  'privacy',
  'Voodu — Política de Privacidade',
  'O que o Voodu guarda sobre os visitantes dos seus sites e sobre a sua conta, por quanto tempo, e os seus direitos na LGPD e na CCPA.',
);

export default function Page() {
  return (
    <LegalPage locale="pt-BR" slug="privacy" title="Política de Privacidade" updated="Última atualização: 26 de dezembro de 2026">
      <PrivacyPt />
    </LegalPage>
  );
}
