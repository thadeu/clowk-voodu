import Link from 'next/link';

export default function TermsEn() {
  return (
    <>
      <p>
        These terms are between you and <strong>Clowk.in</strong>. They cover the console at{' '}
        <strong>cloud.voodu.clowk.in</strong> and the features of Voodu that handle the traffic of your sites. The software
        itself is licensed under the{' '}
        <a href="https://github.com/thadeu/clowk-voodu/blob/main/LICENSE" target="_blank" rel="noreferrer">
          Elastic License 2.0
        </a>
        .
      </p>

      <h2>1. Your account and your servers</h2>
      <ul>
        <li>You keep your account and your access tokens safe, and you answer for what is done with them.</li>
        <li>You add only servers that are yours, or that you are allowed to manage.</li>
        <li>You remain responsible for your servers, your sites, your content and your backups.</li>
        <li>You do not use the service for anything illegal, or to attack or overload the systems of others.</li>
      </ul>

      <h2>2. Data of the visitors of your sites</h2>
      <p>
        When you turn on Traffic Analytics, you decide to collect data about the people who visit your sites, including
        their IP address. You are the controller of that data. If you use cloud.voodu.clowk.in, Clowk.in is your processor:
        we store it for you, we follow the periods that you set, and we do not use it for anything else.
      </p>
      <ul>
        <li>You tell your visitors about it, and you have a legal basis for it.</li>
        <li>You answer their requests. The console lets you delete an IP address.</li>
        <li>You give access to full addresses only to people who need it.</li>
      </ul>

      <h3>Text for your own privacy page</h3>
      <p>You can copy this and adjust the periods to your settings:</p>
      <blockquote>
        <p>
          To keep this site secure and working, our server records each request: IP address, approximate country, page
          visited, browser, type of device and response. The IP address is deleted after 24 hours, and the other data after
          7 days. We do not use this data for advertising and we do not sell it.
        </p>
      </blockquote>

      <h2>3. Firewall</h2>
      <p>
        The firewall (WAF) helps to stop scanners and simple abuse. It does not inspect the body of requests, it does not
        absorb a large denial-of-service attack, and it does not promise to stop every attack.
      </p>
      <ul>
        <li>You are responsible for the rules that you turn on, including those that block real visitors by mistake.</li>
        <li>Use the record mode first: it shows what a rule would do and blocks nothing.</li>
        <li>
          Countries are estimated from the IP address and can be wrong. Do not depend on them alone to follow a law or a
          contract.
        </li>
      </ul>

      <h2>4. Plans</h2>
      <p>
        The limits and prices of each plan are shown in the console. We tell you before a price that you pay changes.
      </p>

      <h2>5. Availability and changes</h2>
      <p>
        We work to keep the service available, but we do not promise that it never stops. Your sites do not depend on the
        console: they keep working on your servers if it is offline. We may change or end a feature, and we give notice when
        that affects you in an important way.
      </p>

      <h2>6. Ending</h2>
      <p>
        You can stop using the service at any time. We may suspend an account that breaks these terms or puts others at
        risk.
      </p>

      <h2>7. Liability</h2>
      <p>
        The service is provided as it is. As far as the law allows, Clowk.in is not liable for indirect losses, such as lost
        profit, data or business. Nothing here removes a right that the law gives you and does not let you waive.
      </p>

      <h2>8. Privacy</h2>
      <p>
        See the <Link href="/privacy/">Privacy Policy</Link>.
      </p>

      <h2>9. Changes to these terms</h2>
      <p>
        If these terms change, the date at the top changes too. We announce important changes in the console before they
        take effect. To talk to us, use “Write to us” in the menu of your account.
      </p>
    </>
  );
}
