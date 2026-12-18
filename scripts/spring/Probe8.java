import io.camunda.zeebe.process.test.engine.EngineFactory;
import java.time.Duration;

class Probe8 {
  public static void main(String[] args) throws Exception {
    var engine = EngineFactory.create();
    engine.start();
    try (var client = engine.createClient()) {
      client.newDeployResourceCommand().addResourceFile("instant.bpmn").send().join();
      var bean =
          (com.sun.management.OperatingSystemMXBean)
              java.lang.management.ManagementFactory.getOperatingSystemMXBean();
      long cpu = 0;
      for (int i = 0; i < Integer.parseInt(args[0]); i++) {
        if (i == 5) cpu = bean.getProcessCpuTime();
        long start = System.nanoTime();
        client
            .newCreateInstanceCommand()
            .bpmnProcessId("Instant")
            .latestVersion()
            .withResult()
            .requestTimeout(Duration.ofSeconds(10))
            .send()
            .join();
        System.out.println("SAMPLE " + (System.nanoTime() - start));
      }
      System.out.println("CPU " + (bean.getProcessCpuTime() - cpu));
      for (String line :
          java.nio.file.Files.readAllLines(java.nio.file.Path.of("/proc/self/status")))
        if (line.startsWith("VmHWM:"))
          System.out.println("RSS " + line.substring(6).trim().split(" ")[0]);
    } catch (Exception failure) {
      failure.printStackTrace();
      System.exit(1);
    } finally {
      engine.stop();
    }
    System.exit(0);
  }
}
