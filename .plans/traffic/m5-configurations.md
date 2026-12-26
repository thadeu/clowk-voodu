# M5: Traffic Configurations

**Objetivo:** cada servidor com a sua configuração, editada em uma tela só.

| Grupo | Opção | Padrão |
|---|---|---|
| Privacy | Client IP: completo, curto ou não guardar | Completo |
| | Apagar IPs depois de 1h, 24h ou 7 dias | 24h |
| | Agrupar IDs nos paths | Ligado |
| What to count | Coletar tráfego | Desligado até você ligar |
| | Ignorar arquivos estáticos | Desligado |
| | Ignorar health checks | Ligado |
| | Ignorar estes IPs | Vazio |
| Storage | Cada requisição: 1, 3, 7 ou 14 dias | 7 dias |
| | Totais por hora: 30 ou 90 dias | 30 dias |
| | Limite de disco | 1 GB |
| Proxy and HTTPS | Confiar na Cloudflare | Ligado (já é assim na v1.0.8) |
| | Outros proxies confiáveis | Vazio |
| | HTTP para HTTPS | **Desligado** nos hosts atuais, ligado nos novos |
| Country database | Versão e atualização | Mensal |
| Alerts | Três alertas prontos (M9) | Desligados |
| Delete | Um IP ou tudo | — |

## Tarefas

1. Controller: `GET` e `PUT /api/pat/v1/traffic/settings`, com escopo `traffic`, validação e registro no trail. Guarda no etcd e manda para o plugin (`caddy:settings`).
2. voodu-caddy: `trust_cloudflare`, `trusted_proxies` e o redirect 308 por host. O redirect nunca pega `/.well-known/acme-challenge/`, e não se aplica quando a Cloudflare está em modo Flexible, porque vira loop. Detectar pelo `X-Forwarded-Proto` antes de ligar e avisar.
3. Webui: a tela, com "All servers" ou um servidor. Se os valores diferem entre servidores, o campo mostra "Mixed" e só muda o que você tocar.
4. Excluir pede confirmação e diz o que será apagado.
5. "Ignorar estes IPs" tira da contagem, mas não tira do WAF.

## Pronto quando

- Mudar uma opção chega aos dois servidores, e a tela mostra qual aplicou e qual falhou.
- `http://cronota.clowk.in` responde 308 para HTTPS.
- Um IP excluído não aparece mais nos arquivos de tráfego nem nos logs do Caddy.
