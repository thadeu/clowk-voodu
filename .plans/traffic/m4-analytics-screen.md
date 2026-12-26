# M4: poller, banco e tela Traffic Analytics

**Objetivo:** a tela aprovada, com dados reais, lida só do banco do Rails.

## Fluxo

```
Caddy → traffic.log → controller (NDJSON) → poller Go → digest → Rails → banco metrics → tela
```

É o mesmo de metrics e activity. A tela não consulta o servidor.

## Tarefas: dados

1. Poller: lane `traffic` em `gems/poller/src/streams/traffic`, no molde da `activity`: pede com 1s de sobreposição e só avança o watermark depois do aceite do Rails.
2. Banco `metrics`, tabela `traffic_requests`: `server_id`, `request_id`, `ts_iso` e `payload` JSON.
   - Virtual columns com `json_extract`: `host`, `path`, `ip`, `visitor`, `country`, `browser`, `os`, `device`, `status`, `bytes`, `waf`.
   - Índice único em `server_id, request_id`, que é a base do upsert.
   - Índice em `server_id, ts_epoch, host, country, status`, que é o que deixa os filtros rápidos.
3. Tabela `traffic_hourly`: totais por hora em `payload` JSON, por host, país e response. Atende 30 dias, os sparklines e a comparação com o período anterior.
4. Ingestão em `PollerDigest::TYPES`, em lote. Totais da hora recalculados a partir das linhas, nunca somados, para uma releitura não contar em dobro.
5. Limpeza:
   - IP: `json_remove(payload, '$.ip')` 24h depois **da requisição**, não da chegada;
   - arquivos temporários do poller apagados logo depois da ingestão;
   - requisições em 7 dias, totais em 30 dias, com `secure_delete` ligado;
   - releitura de dados com mais de 24h já vem sem IP do servidor.
6. `OrphanWarehousePurge` passa a cobrir as tabelas novas.

## Tarefas: tela

1. Rotas `/traffic`, `/traffic/waf` e `/traffic/configurations`; item **Traffic** no grupo Org da sidebar, ao lado de Metrics; abas no topo. WAF e Configurations só aparecem quando existirem.
2. `TrafficWarehouse` (queries) e `TrafficPageData` (um PORO para a página).
3. Componentes Phlex: KPI com sparkline, barras empilhadas, lista com barra, mapa em SVG, tabela de hosts, chips de filtro. Reusar `Components::UI::*` primeiro.
4. Filtros na URL, com Turbo Frame e polling de 30s, como em Metrics. Clicar em qualquer linha filtra a página.
   - Cada bloco (KPIs, responses, mapa e países, hosts e cada lista) carrega sozinho, em um `turbo-frame` lazy com URL própria. A página abre só com o título, os filtros e os espaços reservados.
5. Permissões: Member vê só os servidores que recebeu; IPs só para Admin e Owner (capacidade nova `read_traffic_ips`).
6. Parâmetro `ip` filtrado do log da aplicação.
7. Plano Free limitado a 24h, na consulta e não só no botão.
8. Estados: coleta desligada (com o passo para ligar), sem tráfego, plugin antigo, PAT sem escopo, servidor sem enviar dados há mais de 5 minutos.
9. CLAUDE.md da webui: registrar as cores de Traffic.

## Regras que evitam número errado

- Visitantes em 7 e 30 dias são a **soma dos únicos de cada dia**, e a tela diz isso.
- Em 30 dias, os filtros que não existem ficam desativados. Nunca são ignorados em silêncio.

## Testes

- A mesma remessa duas vezes: mesmos totais.
- IP some do banco e da pasta do poller depois de 24h.
- Soma de dois servidores; filtro sem resultado sem `NaN`.
- Member não recebe IP nem pedindo pela URL.
- Tela inteira com 300 mil requisições em 7 dias: até 3 s sem filtro e até 500 ms com três filtros.
- Tela em 360px, nos temas dark e light, com captura.

## Pronto quando

- Com um servidor fora do ar, a tela abre e diz desde quando ele não envia dados.
- Você passa uma semana sem abrir o Analytics da Cloudflare para responder "quem está batendo no meu host".
