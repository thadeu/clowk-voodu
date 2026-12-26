import { LegalTable } from './LegalPage';

/* Os prazos são os padrões do código. Ver PrivacyEn.tsx. */
export default function PrivacyPt() {
  return (
    <>
      <p>
        O Voodu é feito pela <strong>Clowk.in</strong>. Ele é um software que você roda nos seus servidores, com um console
        que você mesmo hospeda ou usa em <strong>cloud.voodu.clowk.in</strong>. Esta página diz quais dados cada parte
        trata, para quê e por quanto tempo.
      </p>

      <h2>1. Quem decide sobre os dados</h2>
      <LegalTable
        head={['Situação', 'Quem decide', 'Papel da Clowk.in']}
        rows={[
          [
            'Você visita um site hospedado com o Voodu, e o dono usa o próprio console',
            'O dono do site',
            'Nenhum. Os dados nunca chegam até nós',
          ],
          [
            'Você visita um site hospedado com o Voodu, e o dono usa o cloud.voodu.clowk.in',
            'O dono do site',
            'Operadora: guardamos os dados para o dono e seguimos as configurações dele',
          ],
          ['Você tem uma conta no cloud.voodu.clowk.in', 'Clowk.in', 'Controladora'],
        ]}
      />

      <h2>2. Visitantes de sites hospedados com o Voodu</h2>
      <p>
        O Traffic Analytics fica desligado até o dono do servidor ligar. Ligado, o Voodu guarda de cada requisição:
      </p>
      <LegalTable
        head={['Dado', 'Prazo padrão']}
        rows={[
          ['Endereço IP', '24 horas'],
          [
            'Site, caminho sem a query string, método, status da resposta, tamanho, duração, país, navegador, sistema operacional, tipo de dispositivo e o que o firewall fez',
            '7 dias',
          ],
          ['Totais por hora', '30 dias'],
        ]}
      />
      <p>O dono pode escolher outros prazos, encurtar o endereço IP ou não guardar.</p>
      <ul>
        <li>
          Nunca guardamos a query string, cookies, dados de formulário, o corpo da requisição nem o texto completo do
          User-Agent.
        </li>
        <li>Os identificadores do caminho são trocados: /users/42 vira /users/:id.</li>
        <li>
          Os visitantes são contados com um hash feito com um segredo aleatório. O segredo muda todo dia e depois é
          destruído. Assim, ninguém consegue seguir uma pessoa de um dia para o outro.
        </li>
        <li>O país é estimado pelo endereço IP, no próprio servidor. O endereço não é enviado a ninguém.</li>
      </ul>

      <h3>Para quê</h3>
      <p>
        Para proteger os sites contra abuso, encontrar e corrigir problemas e contar acessos. Não usamos esses dados para
        publicidade, para criar perfis nem para decisões automáticas sobre pessoas, além de aceitar, limitar ou bloquear
        uma requisição.
      </p>

      <h3>Onde</h3>
      <p>
        No servidor do dono e no console que ele usa: o próprio ou o cloud.voodu.clowk.in. O endereço IP é apagado dos dois
        quando o prazo termina. Um backup pode manter uma cópia até ser substituído.
      </p>

      <h2>3. Contas no cloud.voodu.clowk.in</h2>
      <p>De quem entra no console, guardamos:</p>
      <ul>
        <li>nome, endereço de e-mail e foto, como o serviço de login informa;</li>
        <li>organizações, servidores e configurações que você cadastra, com os tokens de acesso criptografados;</li>
        <li>métricas, logs, histórico de ações e tráfego que os seus servidores enviam;</li>
        <li>mensagens que você nos escreve.</li>
      </ul>
      <p>
        Usamos esses dados para prestar o serviço, manter a segurança e responder a você. Os dados da conta ficam guardados
        enquanto ela existir.
      </p>

      <h2>4. Quem mais recebe dados</h2>
      <p>
        Não vendemos dados nem compartilhamos para publicidade. As empresas que hospedam, protegem e enviam e-mail para o
        serviço tratam dados em nosso nome, só para esse trabalho. Também podemos entregar dados a uma autoridade quando a
        lei exigir.
      </p>

      <h2>5. Brasil: LGPD</h2>
      <p>
        Tratamos o endereço IP como dado pessoal, nos termos da Lei 13.709/2018 (LGPD). As bases legais são a execução de
        contrato, para as contas (art. 7º, V), e o legítimo interesse, para a segurança e o diagnóstico dos sites (art. 7º,
        IX).
      </p>
      <p>
        Você pode pedir confirmação do tratamento, acesso, correção, anonimização, bloqueio ou eliminação, portabilidade e
        informação sobre quem recebeu os seus dados, e pode se opor ao tratamento (art. 18). Você também pode reclamar à
        ANPD.
      </p>
      <p>Os servidores podem ficar fora do Brasil. Nesse caso, a transferência segue os artigos 33 a 36 da LGPD.</p>

      <h2>6. Estados Unidos</h2>
      <p>
        Os Estados Unidos não têm uma lei federal única como a LGPD. Na Califórnia, a CCPA, alterada pela CPRA, lista o
        endereço IP como informação pessoal. Nos últimos 12 meses, coletamos estas categorias: identificadores (endereço
        IP, e nome e e-mail das contas), atividade na internet (as requisições descritas acima) e localização aproximada
        (país).
      </p>
      <ul>
        <li>
          <strong>Não vendemos informações pessoais nem as compartilhamos</strong> para publicidade comportamental entre
          contextos.
        </li>
        <li>Você pode pedir para saber, acessar, corrigir ou apagar as suas informações pessoais.</li>
        <li>Não tratamos você de forma diferente por usar esses direitos.</li>
      </ul>
      <p>
        Oferecemos os direitos de saber, acessar, corrigir e apagar a moradores de todos os estados, não só da Califórnia.
      </p>

      <h2>7. Como usar os seus direitos</h2>
      <ul>
        <li>
          <strong>Você visitou um site:</strong> fale com o dono do site. Ele pode apagar um endereço IP no console, em
          Traffic, Configurations. Se o site usa o cloud.voodu.clowk.in, ajudamos o dono a responder.
        </li>
        <li>
          <strong>Você tem uma conta:</strong> use “Write to us” no menu da sua conta.
        </li>
      </ul>

      <h2>8. Segurança</h2>
      <p>
        Só o controller do Voodu lê os arquivos com endereços IP no servidor. No console, só donos e admins de uma
        organização veem o endereço completo. Nenhum sistema é perfeitamente seguro, e não prometemos isso.
      </p>

      <h2>9. Dados de país</h2>
      <p>
        <a href="https://db-ip.com" target="_blank" rel="noreferrer">
          IP Geolocation by DB-IP
        </a>
        , sob a licença Creative Commons Attribution 4.0.
      </p>

      <h2>10. Mudanças</h2>
      <p>
        Se esta página mudar, a data no topo muda também. Avisamos sobre mudanças importantes no console.
      </p>
    </>
  );
}
