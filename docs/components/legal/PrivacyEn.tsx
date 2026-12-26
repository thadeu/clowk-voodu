import { LegalTable } from './LegalPage';

/* The periods here are defaults in the code: internal/traffic/traffic.go
 * (DefaultSettings) and the traffic warehouse of voodu-webui. If one changes
 * there, it changes here. */
export default function PrivacyEn() {
  return (
    <>
      <p>
        Voodu is made by <strong>Clowk.in</strong>. It is software that you run on your own servers, and a console that
        you run yourself or use at <strong>cloud.voodu.clowk.in</strong>. This page says what data each part handles, why,
        and for how long.
      </p>

      <h2>1. Who decides about the data</h2>
      <LegalTable
        head={['Situation', 'Who decides', 'Role of Clowk.in']}
        rows={[
          [
            'You visit a site hosted with Voodu, and its owner runs their own console',
            'The owner of the site',
            'None. The data never reaches us',
          ],
          [
            'You visit a site hosted with Voodu, and its owner uses cloud.voodu.clowk.in',
            'The owner of the site',
            'Processor: we store the data for the owner and follow their settings',
          ],
          ['You have an account at cloud.voodu.clowk.in', 'Clowk.in', 'Controller'],
        ]}
      />

      <h2>2. Visitors of sites hosted with Voodu</h2>
      <p>
        Traffic Analytics is off until the owner of the server turns it on. When it is on, Voodu stores for each request:
      </p>
      <LegalTable
        head={['Data', 'Kept for, by default']}
        rows={[
          ['IP address', '24 hours'],
          [
            'Site, path without the query string, method, response status, size, duration, country, browser, operating system, type of device, and what the firewall did',
            '7 days',
          ],
          ['Totals per hour', '30 days'],
        ]}
      />
      <p>The owner can choose other periods, shorten the IP address, or not store it.</p>
      <ul>
        <li>
          We never store the query string, cookies, form data, the body of a request, or the full User-Agent text.
        </li>
        <li>Ids in a path are replaced: /users/42 is stored as /users/:id.</li>
        <li>
          Visitors are counted with a hash made with a random secret. The secret changes every day and is then destroyed,
          so nobody can follow a person from one day to another.
        </li>
        <li>The country is estimated from the IP address, on the server itself. The address is not sent to anyone.</li>
      </ul>

      <h3>Why</h3>
      <p>
        To protect the sites from abuse, to find and fix problems, and to count visits. We do not use this data for
        advertising, to build profiles, or to make automated decisions about people, other than to accept, slow down or
        block a request.
      </p>

      <h3>Where</h3>
      <p>
        On the server of the owner, and in the console that the owner uses: their own, or cloud.voodu.clowk.in. An IP
        address is deleted from both when its time is over. A backup may keep a copy until the backup itself is replaced.
      </p>

      <h2>3. Accounts at cloud.voodu.clowk.in</h2>
      <p>For people who sign in to the console, we store:</p>
      <ul>
        <li>name, e-mail address and picture, as the sign-in service gives them;</li>
        <li>organizations, servers and settings that you add, with access tokens encrypted;</li>
        <li>metrics, logs, history of actions and traffic that your servers send;</li>
        <li>messages that you write to us.</li>
      </ul>
      <p>
        We use them to provide the service, to keep it secure, and to answer you. We keep account data while the account
        exists.
      </p>

      <h2>4. Who else receives data</h2>
      <p>
        We do not sell data and we do not share it for advertising. The companies that host, protect and send e-mail for
        the service process data for us, only to do that work. We may also give data to an authority when the law requires
        it.
      </p>

      <h2>5. Brazil: LGPD</h2>
      <p>
        We treat an IP address as personal data under the Brazilian data protection law (Lei 13.709/2018). The legal bases
        are the performance of a contract for accounts (art. 7, V) and legitimate interest for the security and diagnosis
        of the sites (art. 7, IX).
      </p>
      <p>
        You can ask for confirmation, access, correction, anonymization, blocking or deletion, portability, and information
        about who received your data, and you can object to the processing (art. 18). You can also file a complaint with the
        Brazilian authority, the ANPD.
      </p>
      <p>
        Servers can be outside Brazil. In that case the transfer follows articles 33 to 36 of the LGPD.
      </p>

      <h2>6. United States</h2>
      <p>
        The United States has no single federal law like the LGPD. In California, the CCPA, as amended by the CPRA, lists
        the IP address as personal information. In the last 12 months we collected these categories: identifiers (IP
        address, and name and e-mail address of accounts), internet activity (the requests described above), and
        approximate location (country).
      </p>
      <ul>
        <li>
          <strong>We do not sell personal information, and we do not share it</strong> for cross-context behavioral
          advertising.
        </li>
        <li>You can ask to know, access, correct or delete your personal information.</li>
        <li>We do not treat you differently for using these rights.</li>
      </ul>
      <p>We give the rights to know, access, correct and delete to residents of every state, not only California.</p>

      <h2>7. How to use your rights</h2>
      <ul>
        <li>
          <strong>You visited a site:</strong> ask the owner of that site. They can delete an IP address in the console, in
          Traffic, Configurations. If the site uses cloud.voodu.clowk.in, we help the owner to answer you.
        </li>
        <li>
          <strong>You have an account:</strong> use “Write to us” in the menu of your account.
        </li>
      </ul>

      <h2>8. Security</h2>
      <p>
        The files with IP addresses can be read only by the Voodu controller on the server. In the console, only owners and
        admins of an organization see full addresses. No system is perfectly secure, and we do not promise that.
      </p>

      <h2>9. Country data</h2>
      <p>
        <a href="https://db-ip.com" target="_blank" rel="noreferrer">
          IP Geolocation by DB-IP
        </a>
        , under the Creative Commons Attribution 4.0 licence.
      </p>

      <h2>10. Changes</h2>
      <p>If this page changes, the date at the top changes too. We announce important changes in the console.</p>
    </>
  );
}
