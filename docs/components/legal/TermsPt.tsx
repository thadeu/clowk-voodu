import Link from 'next/link';

export default function TermsPt() {
  return (
    <>
      <p>
        Estes termos são entre você e a <strong>Clowk.in</strong>. Eles cobrem o console em{' '}
        <strong>cloud.voodu.clowk.in</strong> e os recursos do Voodu que tratam o tráfego dos seus sites. O software em si
        está sob a{' '}
        <a href="https://github.com/thadeu/clowk-voodu/blob/main/LICENSE" target="_blank" rel="noreferrer">
          Elastic License 2.0
        </a>
        .
      </p>

      <h2>1. Sua conta e seus servidores</h2>
      <ul>
        <li>Você protege a sua conta e os seus tokens de acesso, e responde pelo que for feito com eles.</li>
        <li>Você cadastra só servidores seus ou que tem permissão para administrar.</li>
        <li>Você continua responsável pelos seus servidores, sites, conteúdo e backups.</li>
        <li>Você não usa o serviço para nada ilegal nem para atacar ou sobrecarregar sistemas de outras pessoas.</li>
      </ul>

      <h2>2. Dados dos visitantes dos seus sites</h2>
      <p>
        Ao ligar o Traffic Analytics, você decide coletar dados de quem visita os seus sites, inclusive o endereço IP. Você
        é o controlador desses dados. Se você usa o cloud.voodu.clowk.in, a Clowk.in é a sua operadora: guardamos os dados
        para você, seguimos os prazos que você define e não os usamos para mais nada.
      </p>
      <ul>
        <li>Você avisa os seus visitantes e tem uma base legal para a coleta.</li>
        <li>Você responde aos pedidos deles. O console permite apagar um endereço IP.</li>
        <li>Você dá acesso aos endereços completos só a quem precisa.</li>
      </ul>

      <h3>Texto para a sua página de privacidade</h3>
      <p>Você pode copiar este texto e ajustar os prazos às suas configurações:</p>
      <blockquote>
        <p>
          Para manter este site seguro e funcionando, nosso servidor registra cada requisição: endereço IP, país
          aproximado, página visitada, navegador, tipo de dispositivo e resposta. O endereço IP é apagado depois de 24
          horas, e os outros dados, depois de 7 dias. Não usamos esses dados para publicidade e não os vendemos.
        </p>
      </blockquote>

      <h2>3. Firewall</h2>
      <p>
        O firewall (WAF) ajuda a parar scanners e abusos simples. Ele não inspeciona o corpo das requisições, não absorve
        um grande ataque de negação de serviço e não promete parar todo ataque.
      </p>
      <ul>
        <li>Você responde pelas regras que liga, inclusive as que bloquearem visitantes reais por engano.</li>
        <li>Use primeiro o modo de registro: ele mostra o que a regra faria e não bloqueia nada.</li>
        <li>
          O país é estimado pelo endereço IP e pode estar errado. Não dependa só dele para cumprir uma lei ou um contrato.
        </li>
      </ul>

      <h2>4. Planos</h2>
      <p>O console mostra os limites e os preços de cada plano. Avisamos antes de mudar um preço que você paga.</p>

      <h2>5. Disponibilidade e mudanças</h2>
      <p>
        Trabalhamos para manter o serviço no ar, mas não prometemos que ele nunca pare. Os seus sites não dependem do
        console: eles continuam funcionando nos seus servidores se o console estiver fora do ar. Podemos mudar ou encerrar
        um recurso, e avisamos quando isso afetar você de forma importante.
      </p>

      <h2>6. Encerramento</h2>
      <p>
        Você pode parar de usar o serviço quando quiser. Podemos suspender uma conta que viole estes termos ou coloque
        outras pessoas em risco.
      </p>

      <h2>7. Responsabilidade</h2>
      <p>
        O serviço é oferecido como está. Até onde a lei permite, a Clowk.in não responde por perdas indiretas, como lucro,
        dados ou negócios perdidos. Nada aqui retira um direito que a lei garante a você e do qual não se pode abrir mão.
      </p>

      <h2>8. Privacidade</h2>
      <p>
        Veja a <Link href="/pt-br/privacy/">Política de Privacidade</Link>.
      </p>

      <h2>9. Mudanças nestes termos</h2>
      <p>
        Se estes termos mudarem, a data no topo muda também. Avisamos sobre mudanças importantes no console antes de elas
        valerem. Para falar com a gente, use “Write to us” no menu da sua conta.
      </p>
    </>
  );
}
