import LegalPage, { legalMetadata } from '@/components/legal/LegalPage';
import TermsPt from '@/components/legal/TermsPt';

export const metadata = legalMetadata(
  'pt-BR',
  'terms',
  'Voodu — Termos de Serviço',
  'Os termos do console do Voodu em cloud.voodu.clowk.in, do Traffic Analytics e do firewall.',
);

export default function Page() {
  return (
    <LegalPage locale="pt-BR" slug="terms" title="Termos de Serviço" updated="Última atualização: 26 de dezembro de 2026">
      <TermsPt />
    </LegalPage>
  );
}
