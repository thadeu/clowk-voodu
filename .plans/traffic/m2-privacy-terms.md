# M2: Privacy e Terms

**Objetivo:** dizer a verdade sobre o IP antes de começar a guardá-lo.

## Onde

- A landing do Voodu (`clowk-voodu/docs`, voodu.clowk.in) **não tem** Privacy nem Terms. As duas páginas nascem aqui.
- A `clowk-lp` tem Terms em inglês e português, que dizem cobrir só o Clowk auth. Ela não tem Privacy. Entra só um link para as páginas do Voodu.

## Quem responde por quê

| Situação | Quem decide sobre os dados | Papel da Clowk |
|---|---|---|
| Visitante de um site hospedado com Voodu | O dono do servidor | Nenhum acesso, se a webui é própria. Operadora, se ele usa `cloud.voodu.clowk.in`: **guarda o IP por 24h** em nome do dono do servidor |
| Conta em `cloud.voodu.clowk.in` | Clowk | Controladora |

## Conteúdo da Privacy

1. O que é coletado: IP, país, path sem query string, navegador, sistema, dispositivo, response, tamanho e duração.
2. Para quê: segurança, diagnóstico e contagem de acessos. Sem anúncio e sem venda.
3. Onde e por quanto tempo: no servidor do cliente e na webui que ele usa (a dele ou a `cloud.voodu.clowk.in`). IP por 24h por padrão, requisições por 7 dias, totais por 30 dias.
   - Backups: dizer por quanto tempo um backup do banco pode manter um IP já apagado. **Confirmar a rotina de backup da cloud antes de escrever o prazo.**
4. **LGPD:** IP tratado como dado pessoal; base legal de legítimo interesse; direitos do art. 18; transferência internacional, se o servidor ficar fora do Brasil.
5. **Estados Unidos:** não existe uma lei federal geral como a LGPD. O texto cobre a CCPA/CPRA da Califórnia, que lista o IP como informação pessoal, e diz que os direitos de acesso e exclusão valem para moradores de qualquer estado. Declara que não há venda nem "sharing".
6. Como pedir acesso ou exclusão, e como o cliente faz isso na tela (M5).
7. Atribuição da DB-IP.

## Conteúdo dos Terms

- O cliente é responsável por avisar os visitantes dele. Incluir um **texto pronto** para ele colar na própria Privacy.
- O WAF é ajuda, não garantia: sem promessa de bloquear todo ataque, e o cliente responde pelas regras que cria.
- Base de países aproximada.

## Quem assina

**Clowk.in**, sem CNPJ e sem e-mail por enquanto (decisão de 2026-12-26). As páginas usam só o nome.

- **Pendência:** a LGPD (art. 41) pede a identidade e o contato do encarregado, em público. Incluir um canal de contato antes de abrir a coleta para clientes.

- **Revisão de um advogado.** Eu escrevo o texto, mas isso não substitui parecer jurídico.

## Pronto quando

- Páginas no ar em inglês e português, com data, link no rodapé e no sitemap.
- Cada prazo do texto bate com o padrão do código do M1, do M3 e do M4.
