# M1: log de tráfego no voodu-caddy

**Objetivo:** o Caddy entrega ao controller o que a tela precisa, sem deixar IP esquecido em disco.

## Achado que muda o plano

O `access.log` atual roda por tamanho (100 MB) e fica até 7 dias. Pôr o IP nele quebraria a promessa de 24h. Por isso o IP vai para um **segundo arquivo**, e o `access.log` continua igual para as métricas que já existem.

O `access.log` também grava a **query string inteira** hoje. Links com `?token=` ou `?code=` ficam em disco por até 7 dias. Isso se corrige aqui.

## Tarefas

1. Novo `/opt/voodu/caddy/settings.json`, lido por `BuildCaddyConfig`. Sem o arquivo, a config gerada é a de hoje, exceto pela query string.
2. Com `traffic.enabled`, um segundo logger grava `/var/log/caddy/traffic.log`:
   - campos: `ts`, `client_ip`, `method`, `host`, `uri`, `status`, `size`, `duration` e `ua`;
   - `ua` entra por `log_append`; os outros headers continuam apagados;
   - `ip_mode`: `full`, `short` (filtro `ip_mask` /24 e /48) ou `off`;
   - gira a cada 15 minutos (`roll_minutes`), para girar mesmo sem tráfego, sem gzip;
   - guarda 4 arquivos: é só um buffer de uma hora para o controller. A retenção do IP fica no controller, em um lugar só.
3. Tirar a query string (`\?.*`) dos dois logs.
4. Comando `voodu caddy:settings`, que recebe o JSON, valida e recarrega.
5. README com o formato do log e as permissões do arquivo (0600).

## Testes

- Golden da config: sem settings, com `full`, `short` e `off`.
- Config gerada aceita por `caddy validate`, inclusive com ingress `tcp {}`.
- Os testes atuais do `access.log` continuam passando.

## Pronto quando

- Atualizar o plugin sem settings não muda nada além da query string.
- Com a coleta ligada, um pedido vindo da Cloudflare grava o IP do visitante.
- Um site parado não guarda IP no Caddy por mais de uma hora e meia.

**Release:** `tag(minor)`, v1.1.0.
