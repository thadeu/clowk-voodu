# Bots e flood: próxima etapa do WAF

Status: `[ ]` não iniciado. Começa depois das [conferências do Traffic](traffic-checks.md).

**Objetivo:** parar bots e floods de requisições no próprio servidor, também em hosts DNS-only e em domínios de dois ou
mais níveis, onde a proteção da Cloudflare não chega.

## O que já existe

| Proteção | O que faz |
|---|---|
| Scanner paths | bloqueia `/.env`, `/.git`, `/wp-login.php` e outros caminhos de scanner |
| Attack tools | bloqueia sqlmap, Nikto, Nuclei e outras ferramentas que dizem quem são |
| Too many requests, Sign-in guard | 429 para o IP que passa do limite |
| Only through Cloudflare | recusa quem contorna a Cloudflare |

O bloqueio acontece no Caddy, antes de o pedido chegar ao app.

## Antes de escolher a ordem

Olhar uma ou duas semanas de Traffic e responder: o que mais incomoda é scanner, crawler de IA, força bruta ou flood?
A ordem abaixo vai do mais simples ao mais caro. O que os dados mostrarem vence esta ordem.

## Ordem

| # | Milestone | Repositório | Tamanho |
|---|---|---|---|
| B1 `[ ]` | Crawlers de IA e de SEO | voodu-webui | pequeno |
| B2 `[ ]` | Bots falsos | os três do Voodu | médio |
| B3 `[ ]` | Flood: bloqueio por um tempo no firewall do Linux | clowk-voodu, voodu-webui | médio |
| B4 `[ ]` | Desafio leve no navegador | voodu-caddy, voodu-webui | grande |

### B1: crawlers de IA e de SEO

1. Duas proteções novas em `WafProtection::ALL`, no molde de `attack_tools`: uma para crawlers de IA, outra para crawlers de SEO.
2. Separar, na descrição, o crawler que treina modelos do que busca uma página a pedido de uma pessoa. Bloquear o segundo tira o site das respostas.
3. Nunca incluir Googlebot nem Bingbot.

**Pronto quando:** ligar a proteção marca os crawlers em `record`, e a busca do Google continua entrando.

### B2: bots falsos

1. Quem diz ser Googlebot ou Bingbot precisa vir de uma faixa de IP publicada pelo Google ou pela Microsoft.
2. O controller baixa as listas oficiais uma vez por dia. Usar as faixas, e não DNS reverso: decide em memória e não envia o IP do visitante a ninguém.
3. Lista ausente ou velha: a proteção sai da config e aparece como inativa, com o motivo. Nunca bloqueia no escuro.
4. Mostrar em Traffic Analytics a divisão entre bot verificado, bot declarado e bot falso.

**Pronto quando:** um `curl` com o User-Agent do Googlebot recebe 403, e o Googlebot real, não.

### B3: flood

1. O IP que insiste depois de muitos 429 entra em uma lista com prazo no nftables e nem chega ao Caddy.
2. Só vale para as portas 80 e 443. O SSH nunca entra na regra.
3. **Nunca bloquear a Cloudflare, redes privadas nem os IPs permitidos em uma regra `allow`.** Atrás de um proxy, o IP da conexão é o do proxy: bloquear ali derruba todos os visitantes. Nesse caso, só o Caddy decide.
4. A regra fica antes do DNAT do Docker. Na cadeia `INPUT`, o tráfego de uma porta publicada não passa.
5. IPv6 conta e bloqueia por /64. A lista tem tamanho máximo e some sozinha.
6. `vd waf off` também limpa a lista. A tela mostra quem está bloqueado e até quando, com "Unblock".
7. Conferir os timeouts do Caddy para conexões lentas (slowloris).

**Pronto quando:** em um teste de carga de um IP, a CPU do Caddy cai depois do bloqueio, outro IP segue normal e o SSH continua aberto.

### B4: desafio leve

1. Uma página pede um cálculo ao navegador (prova de trabalho) e devolve um cookie assinado, com prazo. Sem CAPTCHA e sem serviço externo.
2. Ação nova na regra: `challenge`. Nunca é o padrão de um host inteiro.
3. Fora do desafio: APIs, webhooks, `/.well-known/`, WebSocket, bots verificados do B2 e pedidos que não são GET de página.
4. Antes de escrever, avaliar os módulos que já existem para o Caddy. Um módulo próprio é código que roda em cada requisição.
5. Medir no celular: o cálculo precisa terminar em menos de um segundo em um aparelho simples.

**Pronto quando:** um script simples não passa, uma pessoa passa sem clicar em nada, e a API do mesmo host não muda.

## Regras para todos

- Tudo nasce desligado, e o primeiro uso é em teste (`trial_since`).
- Uma falha aqui nunca derruba o site nem trava um deploy.
- Os casos do `waf_cases.json` são compartilhados entre voodu-caddy e voodu-webui: mudar nos dois.
- A Privacy muda junto quando a proteção guarda algo novo: a lista de IPs do B3 e o cookie do B4.

## Fora deste plano: DDoS de volume

Um ataque que enche o link do servidor não se resolve com software no próprio servidor. Isso pede uma rede na frente: a
proteção do provedor ou a Cloudflare.

Por isso, no produto e na landing, o nome é **proteção contra bots e flood**, nunca "proteção DDoS".
