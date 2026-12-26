# Traffic: plano de execução

Traffic mostra quem acessa os hosts do Voodu e deixa bloquear o que não presta, sem abrir a Cloudflare.
São três áreas: **Traffic Analytics**, **Traffic WAF** e **Traffic Configurations**.

Telas: https://claude.ai/artifact/8cs12Ff56QvX7G68jzD9QY

## Ordem

| # | Milestone | Repositório | Depende de |
|---|---|---|---|
| [M1](m1-caddy-traffic-log.md) `[x]` | Log de tráfego com IP, User-Agent e sem query string | voodu-caddy | — |
| [M2](m2-privacy-terms.md) `[x]` | Privacy e Terms: LGPD e leis dos EUA | clowk-voodu/docs, clowk-lp | — |
| [M3](m3-collect-store-api.md) `[x]` | Coleta, país, NDJSON e dump | clowk-voodu | M1 |
| [M4](m4-analytics-screen.md) `[ ]` | Poller, banco e tela Traffic Analytics | voodu-webui | M2, M3 |
| [M5](m5-configurations.md) `[ ]` | Traffic Configurations | os três do Voodu | M4 |
| [M6](m6-waf-engine.md) `[ ]` | Motor do WAF: allow, block, record | os três do Voodu | M5 |
| [M7](m7-waf-screen.md) `[ ]` | Telas do WAF | voodu-webui | M6 |
| [M8](m8-rate-limit.md) `[ ]` | Slow down e "Only through Cloudflare" | os três do Voodu | M7 |
| [M9](m9-alerts.md) `[ ]` | Alertas de tráfego | voodu-webui | M4 (o do WAF pede M7) |

M1 e M2 podem andar juntos. **M2 precisa estar no ar antes de a coleta de IP ligar em produção.**
M4 já entrega valor sozinho. O WAF começa só depois de a coleta rodar alguns dias, porque é ela que mostra o que bloquear.

`[x]` quer dizer pronto e testado no código. As conferências em um servidor real estão no fim de cada plano e ainda faltam.

## Decisões fechadas

- O IP completo fica 24h no servidor e na webui, contadas a partir da requisição. Depois é apagado nos dois lados.
- Cada requisição fica 7 dias, com limite de disco. Os totais por hora ficam 30 dias.
- Em 30 dias, só dá para filtrar por host, país e response.
- O país vem de uma base local (DB-IP Lite), com o link de atribuição que a licença pede.
- Sem token da Cloudflare na webui.
- No plano Free, a tela mostra só 24h.

## Decisões que este plano toma (diga se quiser outra)

1. **O mesmo fluxo de metrics e activity:** o controller grava NDJSON, o poller puxa o dump e o Rails salva no banco `metrics`. A tela só lê do Rails. Nenhum banco novo no controller.
2. **Campos em JSON com virtual columns** nas tabelas do banco `metrics`. No `primary`, que pode ser Postgres, só o campo JSON.
3. **O Rails é a fonte das regras do WAF e das configurações.** Um job envia por PAT, o controller guarda no etcd embutido e o Caddy decide em memória. Se a webui cair, o WAF continua.
4. **Escopo novo de PAT: `traffic`,** para o dump, as configurações e o WAF. Quem já tem PAT precisa criar outro.
5. **Tudo nasce desligado para quem atualiza.** Coleta, HTTP para HTTPS e WAF só ligam por escolha.
6. **Cores:** 4xx em âmbar e 5xx em vermelho, como já é na webui. "Block" também em vermelho, uma exceção à regra "vermelho só para erro", a registrar no CLAUDE.md da webui.

## O que foi provado antes de escrever

Teste em um Caddy 2.11.4 compilado com os módulos de hoje mais `caddy-maxmind-geolocation` v1.0.3 e `caddy-ratelimit` v0.1.0. Não foi testado em um servidor real.

| Pergunta | Resultado |
|---|---|
| Bloqueia por path, User-Agent e país, com o IP real vindo do proxy? | Sim, 403 |
| `/%2eenv`, `/.ENV` e `//.env` escapam da regra? | Não, todos deram 403 |
| "A primeira regra que bate decide" funciona? | Sim, com rotas no mesmo `group` |
| Dá para só registrar, sem bloquear? | Sim, com `log_append`, sem módulo extra |
| O limite por IP sobrevive ao reload da config? | Sim |
| Custa latência? | Sem diferença com 5 regras; cerca de 0,06 ms a mais com 200 (uma medição, em loopback) |
| Uma regra inválida derruba o site? | Não, mas **o Caddy recusa a config inteira** |
| E se faltar a base de países? | **Também recusa a config inteira** |
| Um site parado gira o log de 1 em 1 hora? | Só com `roll_minutes`; com `roll_interval` o arquivo fica parado |

### JSON com virtual columns

Montar a tela inteira no SQLite, com 300 mil requisições geradas, uma medição:

| | Sem filtro | Três filtros | Disco |
|---|---|---|---|
| Colunas reais | 1,1 s | 0,3 s | 34 MB |
| JSON e virtual columns | 2,5 s | 2,0 s | 69 MB |
| JSON, virtual columns e índice com host, país e status | 2,1 s | 0,2 s | 76 MB |

Usa o dobro de disco, mas um campo novo não reescreve as linhas antigas. O volume atual é de cerca de 52 mil em 7 dias.

### Cuidado do WAF

As duas recusas do Caddy definem o cuidado principal do M6: sem proteção, uma regra ruim travaria também os deploys e ingresses novos.

## Limites

- O Voodu vê só o que chega ao Caddy. O que a Cloudflare responde do cache, bloqueia ou devolve como 52x não aparece.
- O WAF para scanners e abuso. Não inspeciona o corpo da requisição (SQL injection, XSS) nem segura um DDoS de volume: para isso a Cloudflare continua na frente.
- IP real atrás da Cloudflare exige o voodu-caddy v1.0.8 ativo em cada servidor.

## Regras de execução

- Cada milestone é uma sessão ou mais, com testes, e termina com o critério de pronto conferido.
- Commits sem push. Push e `tag(...)` só com o seu OK, um repositório por vez.
- Status: `[ ]` não iniciado, `[~]` em andamento, `[x]` pronto.
